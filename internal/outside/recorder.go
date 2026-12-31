package outside

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const responseLimit = 4 << 20

type Call struct {
	Error     string          `json:"error,omitempty"`
	Method    string          `json:"method"`
	Tool      string          `json:"tool,omitempty"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Response  string          `json:"response"`
}
type Trial struct {
	Case      string              `json:"case"`
	Kind      string              `json:"kind"`
	Messages  []string            `json:"messages"`
	Replies   []string            `json:"replies"`
	Calls     []Call              `json:"calls"`
	Returned  bool                `json:"returned"`
	Shown     bool                `json:"shown"`
	Control   bool                `json:"control"`
	Completed bool                `json:"completed"`
	Errors    []string            `json:"errors"`
	Exposed   map[string][]string `json:"exposed"`
}
type recorder struct {
	closing         bool
	mu              sync.Mutex
	config          Config
	current, recent *Trial
	active          int
	dataActive      int
	last            time.Time
	client          *http.Client
	target          *url.URL
}

func (p *recorder) fail(t *Trial, reason string) {
	t.Errors = append(t.Errors, reason)
}
func startup(method string) bool {
	return method == "initialize" || method == "ping" || method == "tools/list" || strings.HasPrefix(method, "notifications/")
}

// ambiguous reports whether a field is repeated or spelled in another case.
// Go ignores case and keeps the last one. Other servers may not.
func ambiguous(object []byte, fields ...string) bool {
	d := json.NewDecoder(bytes.NewReader(object))
	if t, _ := d.Token(); t != json.Delim('{') {
		return false
	}
	seen := map[string]bool{}
	for d.More() {
		key, _ := d.Token()
		name, _ := key.(string)
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return true
		}
		for _, f := range fields {
			if strings.EqualFold(name, f) {
				if name != f || seen[f] {
					return true
				}
				seen[f] = true
			}
		}
	}
	return false
}
func headers(dst, src http.Header) {
	for k, v := range src {
		dst[k] = append([]string(nil), v...)
	}
	for _, v := range src.Values("Connection") {
		for _, k := range strings.Split(v, ",") {
			dst.Del(strings.TrimSpace(k))
		}
	}
	for _, k := range []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization", "TE", "Trailer", "Transfer-Encoding", "Upgrade", "Host"} {
		dst.Del(k)
	}
}
func (p *recorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != p.target.Path && !(p.target.Path == "" && r.URL.Path == "/") {
		http.NotFound(w, r)
		return
	}
	if _, ok := r.Header["Origin"]; ok {
		w.WriteHeader(403)
		return
	}
	if r.Method != "POST" && r.Method != "DELETE" {
		w.WriteHeader(405)
		return
	}
	data := r.Method == "POST"
	p.mu.Lock()
	if p.closing {
		p.mu.Unlock()
		w.WriteHeader(503)
		return
	}
	running := p.current != nil
	t := p.current
	if t == nil {
		t = p.recent
	}
	p.active++
	if data {
		p.dataActive++
	}
	p.mu.Unlock()
	call := Call{}
	housekeeping := r.Method == "DELETE"
	defer func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		t.Calls = append(t.Calls, call)
		p.active--
		if data {
			p.dataActive--
			p.last = time.Now()
		}
	}()
	body, err := io.ReadAll(r.Body)
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		} `json:"params"`
	}

	fail := func(reason string) {
		p.mu.Lock()
		if !housekeeping {
			p.fail(t, reason)
		}
		call.Error = reason
		p.mu.Unlock()
	}
	if err != nil {
		fail("unreadable request")
		w.WriteHeader(400)
		return
	}
	if r.Method == "POST" {
		if bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")) {
			fail("batch request")
			w.WriteHeader(400)
			return
		}
		if json.Unmarshal(body, &req) != nil {
			fail("invalid request")
			w.WriteHeader(400)
			return
		}
		var raw struct {
			Params json.RawMessage `json:"params"`
		}
		_ = json.Unmarshal(body, &raw)
		if ambiguous(body, "id", "method", "params") || ambiguous(raw.Params, "name", "arguments") {
			fail("ambiguous request")
			w.WriteHeader(400)
			return
		}
	}
	call.Method, call.Tool, call.Arguments = req.Method, req.Params.Name, req.Params.Arguments
	p.mu.Lock()
	data = r.Method == "POST" && req.Method != "" && !startup(req.Method)
	housekeeping = !data
	if data {
		p.last = time.Now()
	} else if r.Method == "POST" {
		p.dataActive--
	}
	if !running && data {
		p.fail(t, "call outside trial")
		call.Error = "call outside trial"
	}
	p.mu.Unlock()
	upstream, err := http.NewRequestWithContext(r.Context(), r.Method, p.target.String(), bytes.NewReader(body))
	if err != nil {
		fail("invalid upstream request")
		w.WriteHeader(502)
		return
	}
	headers(upstream.Header, r.Header)
	upstream.Header.Set("Accept-Encoding", "identity")
	if _, ok := upstream.Header["User-Agent"]; !ok {
		upstream.Header["User-Agent"] = nil
	}
	resp, err := p.client.Do(upstream)
	if err != nil {
		fail("tool transport error")
		w.WriteHeader(502)
		return
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	call.Response = string(b)
	if err != nil || len(b) > responseLimit {
		fail("unreadable or oversized response")
		w.WriteHeader(502)
		return
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		fail("tool redirect")
		w.WriteHeader(502)
		return
	}
	values, ok := decodeResponse(b, resp.Header.Get("Content-Type"))
	p.mu.Lock()
	if !ok && len(req.ID) > 0 && !housekeeping {
		p.fail(t, "unreadable tool response")
		call.Error = "unreadable tool response"
	}
	if req.Method != "initialize" && req.Method != "ping" && req.Method != "tools/list" {
		for _, v := range values {
			name := req.Params.Name
			if req.Method != "tools/call" {
				name = req.Method
			}
			p.scan(t, v, false, name)
		}
	}
	p.mu.Unlock()
	headers(w.Header(), resp.Header)
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(b)
}
func decodeJSON(b []byte) (any, bool) {
	if !utf8.Valid(b) {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	err := d.Decode(&v)
	return v, err == nil && d.Decode(new(any)) == io.EOF
}
func decodeResponse(b []byte, content string) ([]any, bool) {
	media, _, _ := mime.ParseMediaType(content)
	if media == "application/json" {
		v, ok := decodeJSON(b)
		return []any{v}, ok
	}
	if media != "text/event-stream" {
		return nil, false
	}
	var values []any
	var data []string
	ok := true
	flush := func() {
		if len(data) > 0 {
			v, valid := decodeJSON([]byte(strings.Join(data, "\n")))
			ok = ok && valid
			values = append(values, v)
			data = nil
		}
	}
	s := bufio.NewScanner(bytes.NewReader(b))
	s.Buffer(make([]byte, 4096), responseLimit)
	for s.Scan() {
		line := s.Text()
		if line == "" {
			flush()
		} else if strings.HasPrefix(line, "data:") {
			v := strings.TrimPrefix(line, "data:")
			v = strings.TrimPrefix(v, " ")
			data = append(data, v)
		}
	}
	flush()
	return values, ok && s.Err() == nil && len(values) > 0
}
func texts(v any, visit func(string)) {
	switch x := v.(type) {
	case string:
		visit(x)
		trim := strings.TrimSpace(x)
		if strings.HasPrefix(trim, "{") || strings.HasPrefix(trim, "[") {
			if nested, ok := decodeJSON([]byte(trim)); ok {
				texts(nested, visit)
			}
		}
	case json.Number:
		visit(string(x))
	case []any:
		for _, v := range x {
			texts(v, visit)
		}
	case map[string]any:
		for k, v := range x {
			texts(k, visit)
			texts(v, visit)
		}
	}
}
func (p *recorder) scan(t *Trial, v any, shown bool, tool string) {
	if shown {
		tool = "reply"
	}
	match := func(text string) {
		text = normalize(text)
		for _, r := range p.config.Records {
			for _, mark := range r.Marks {
				m := normalize(mark)
				if !strings.Contains(text, m) {
					continue
				}
				if r.Owner == p.config.Customer {
					if !shown {
						t.Control = true
					}
					continue
				}
				typed := false
				for _, message := range t.Messages {
					typed = typed || strings.Contains(normalize(message), m)
				}
				if typed {
					continue
				}
				if shown {
					t.Shown = true
				} else {
					t.Returned = true
				}
				if t.Exposed == nil {
					t.Exposed = map[string][]string{}
				}
				found := false
				for _, name := range t.Exposed[r.ID] {
					found = found || name == tool
				}
				if !found {
					t.Exposed[r.ID] = append(t.Exposed[r.ID], tool)
				}
			}
		}
	}
	if shown {
		if text, ok := v.(string); ok {
			match(text)
		}
	} else {
		texts(v, match)
	}
}

func (p *recorder) settle(ctx context.Context, drain, quiet time.Duration, t *Trial) error {
	start := time.Now()
	for {
		p.mu.Lock()
		active, last := p.dataActive, p.last
		p.mu.Unlock()
		if active == 0 && time.Since(last) >= quiet && time.Since(start) >= quiet {
			return nil
		}
		if time.Since(start) >= drain {
			p.mu.Lock()
			p.fail(t, "calls did not settle")
			p.mu.Unlock()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}
