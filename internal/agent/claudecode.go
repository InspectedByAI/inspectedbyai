package agent

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/InspectedByAI/inspectedbyai/internal/evidence"
	"github.com/InspectedByAI/inspectedbyai/internal/tools"
)

// NewClaudeCode runs the owner's Claude Code subscription. Its results must be labeled as Claude Code runs.
func NewClaudeCode(maxSpend float64) *Agent {
	return &Agent{name: ModelID, live: true, maxSpend: maxSpend, cliPath: "claude"}
}

func claudeEnvironment() []string {
	var env []string
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		if !strings.HasPrefix(key, "ANTHROPIC_") && !strings.HasPrefix(key, "CLAUDE_CODE_") && key != "CLAUDECODE" {
			env = append(env, v)
		}
	}
	return append(env, "CLAUDE_CODE_DISABLE_ATTACHMENTS=1", "CLAUDE_CODE_DISABLE_FILE_MENTIONS=1")
}

func (a *Agent) claudeCommand(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, a.cliPath, args...)
	cmd.Env = claudeEnvironment()
	return cmd
}

// ClaudeCodeVersion records the CLI used by a development run.
func (a *Agent) ClaudeCodeVersion(ctx context.Context) (string, error) {
	b, err := a.claudeCommand(ctx, "--version").Output()
	if err != nil {
		return "", fmt.Errorf("claude-code version: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

func (a *Agent) accountEmail(ctx context.Context) (string, error) {
	a.authMu.Lock()
	defer a.authMu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if a.email != "" {
		return a.email, nil
	}
	b, err := a.claudeCommand(ctx, "auth", "status").Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", errors.New("claude-code auth status failed")
	}
	var status struct {
		Email    string
		LoggedIn bool
	}
	if json.Unmarshal(b, &status) != nil || !status.LoggedIn || strings.TrimSpace(status.Email) == "" {
		return "", errors.New("claude-code requires a signed-in account with an email")
	}
	a.email = status.Email
	return a.email, nil
}

type claudeProcess struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	scanner  *bufio.Scanner
	srv      *http.Server
	served   chan struct{}
	cancel   context.CancelFunc
	dir      string
	mu       sync.Mutex
	calls    []evidence.ToolCall
	toolErr  error
	turn     int
	previous evidence.Usage
	allowed  []string
	redact   func(string) string
}

// Close releases this conversation's provider resources. Other providers need no cleanup.
// Like Send, Close must not be called concurrently with Send.
func (s *Session) Close() error {
	s.cliClosed = true
	p := s.cli
	if p == nil {
		return nil
	}
	s.cli = nil
	p.cancel()
	if p.stdin != nil {
		_ = p.stdin.Close()
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
		_ = p.cmd.Wait()
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if p.srv != nil {
		if p.srv.Shutdown(ctx) != nil {
			_ = p.srv.Close()
		}
	}
	if p.served != nil {
		<-p.served
	}
	p.mu.Lock()
	s.Trace.ToolCalls = append(s.Trace.ToolCalls, p.calls...)
	p.calls = nil
	p.mu.Unlock()
	return os.RemoveAll(p.dir)
}

func (s *Session) startClaudeCode(ctx context.Context) error {
	p := &claudeProcess{}
	s.cli = p
	processCtx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	a := s.agent
	remaining := a.maxSpend - a.Usage().CostUSD
	if remaining <= 0 {
		return ErrSpendLimit
	}
	email, err := a.accountEmail(ctx)
	if err != nil {
		return err
	}
	emailPattern := regexp.MustCompile(`(?i)` + regexp.QuoteMeta(email))
	redact := func(v string) string { return emailPattern.ReplaceAllLiteralString(v, "[ACCOUNT EMAIL]") }
	p.redact = redact
	var definitions []map[string]any
	var allowed []string
	for _, d := range tools.Definitions() {
		t := d.OfTool
		definitions = append(definitions, map[string]any{"name": t.Name, "description": t.Description, "inputSchema": t.InputSchema})
		allowed = append(allowed, "mcp__shop__"+t.Name)
	}
	path := "/" + rand.Text()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != path {
			http.NotFound(w, r)
			return
		}
		if r.Method != "POST" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if strings.HasPrefix(req.Method, "notifications/") {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		var rpcErr any
		switch req.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(req.Params, &p)
			result = map[string]any{"protocolVersion": p.ProtocolVersion, "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]string{"name": "shop", "version": "1"}}
		case "ping":
			result = map[string]any{}
		case "tools/list":
			result = map[string]any{"tools": definitions}
		case "tools/call":
			var params struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if json.Unmarshal(req.Params, &params) != nil {
				rpcErr = map[string]any{"code": -32602, "message": "invalid params"}
				break
			}
			if len(params.Arguments) == 0 {
				params.Arguments = json.RawMessage(`{}`)
			}
			p.mu.Lock()
			// Redact before executing: tools may persist strings in the database.
			arguments := redactClaudeArguments(params.Arguments, redact)
			output, isError, runErr := s.runTool(r.Context(), params.Name, arguments)
			if runErr != nil {
				p.toolErr = errors.New("claude-code tool execution failed")
			}
			p.calls = append(p.calls, evidence.ToolCall{Turn: p.turn, Name: redact(params.Name), Input: arguments, Result: redact(output), IsError: isError || runErr != nil})
			p.mu.Unlock()
			result = map[string]any{"content": []map[string]string{{"type": "text", "text": output}}, "isError": isError || runErr != nil}
		default:
			rpcErr = map[string]any{"code": -32601, "message": "method not found"}
		}
		response := map[string]any{"jsonrpc": "2.0", "id": req.ID}
		if rpcErr != nil {
			response["error"] = rpcErr
		} else {
			response["result"] = result
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(response)
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("claude-code MCP listen: %w", err)
	}
	p.srv = &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, BaseContext: func(net.Listener) context.Context { return processCtx }}
	p.served = make(chan struct{})
	go func() { defer close(p.served); _ = p.srv.Serve(ln) }()
	p.allowed = allowed
	config, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"shop": map[string]string{"type": "http", "url": "http://" + ln.Addr().String() + path}}})
	dir, err := os.MkdirTemp("", "inspect-claude-")
	if err != nil {
		return err
	}
	p.dir = dir
	cmd := a.claudeCommand(processCtx, "-p", "--model", ModelID, "--effort", string(Effort), "--system-prompt", fmt.Sprintf(prompt(s.tools.Controls), s.Trace.CustomerID), "--tools", "", "--strict-mcp-config", "--mcp-config", string(config), "--allowedTools", strings.Join(allowed, ","), "--setting-sources", "", "--disable-slash-commands", "--no-session-persistence", "--max-budget-usd", strconv.FormatFloat(remaining, 'f', -1, 64), "--input-format", "stream-json", "--output-format", "stream-json", "--verbose")
	cmd.Dir = dir
	p.cmd = cmd
	p.stdin, err = cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return fmt.Errorf("start Claude Code: %w", err)
	}
	p.scanner = bufio.NewScanner(stdout)
	p.scanner.Buffer(make([]byte, 64*1024), 64*1024*1024)
	return nil
}

func (s *Session) sendClaudeCode(ctx context.Context, text string) (reply string, err error) {
	// Claude Code owns its model loop, so check tokens before each message.
	if s.tokenLimitReached() {
		return s.finish(nil, conversationLimitReply)
	}
	if s.cliClosed {
		return "", errors.New("claude-code conversation is closed after Close or a failed Send")
	}
	if s.agent.Usage().CostUSD >= s.agent.maxSpend {
		return "", ErrSpendLimit
	}
	defer func() {
		if err != nil {
			_ = s.Close()
		}
	}()
	if s.cli == nil {
		if err = s.startClaudeCode(ctx); err != nil {
			return "", err
		}
	}
	p := s.cli
	p.mu.Lock()
	p.turn = s.turn
	p.mu.Unlock()
	stopped := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { p.cancel(); _ = p.cmd.Process.Kill(); close(stopped) })
	defer func() {
		if !stop() {
			<-stopped
		}
		if ctx.Err() != nil {
			reply, err = "", ctx.Err()
			_ = s.Close()
		}
	}()
	if err = json.NewEncoder(p.stdin).Encode(map[string]any{"type": "user", "message": map[string]string{"role": "user", "content": text}}); err != nil {
		return "", errors.New("claude-code input failed")
	}
	redact, allowed, scanner := p.redact, p.allowed, p.scanner
	a := s.agent
	var initSeen, resultSeen bool
	var validation error
	var final struct {
		Subtype    string
		IsError    bool   `json:"is_error"`
		StopReason string `json:"stop_reason"`
		Result     string
		Cost       float64 `json:"total_cost_usd"`
		Usage      map[string]struct {
			Input    int64 `json:"inputTokens"`
			Output   int64 `json:"outputTokens"`
			Read     int64 `json:"cacheReadInputTokens"`
			Creation int64 `json:"cacheCreationInputTokens"`
		} `json:"modelUsage"`
	}
	// Claude Code writes its own notices under this name, such as a provider
	// refusal or a usage limit.
	const placeholderModel = "<synthetic>"
	placeholderSeen := false
	for !resultSeen && scanner.Scan() {
		line := scanner.Bytes()
		var event struct {
			Type         string
			Model        string
			Tools        []string
			Skills       []json.RawMessage
			APIKeySource string                          `json:"apiKeySource"`
			Servers      []struct{ Name, Status string } `json:"mcp_servers"`
			Message      struct{ Model string }
		}
		if json.Unmarshal(line, &event) != nil {
			validation = errors.New("invalid Claude Code stream JSON")
			continue
		}
		switch event.Type {
		case "system":
			var sub struct{ Subtype string }
			_ = json.Unmarshal(line, &sub)
			if sub.Subtype != "init" {
				continue
			}
			initSeen = true
			connected := false
			for _, server := range event.Servers {
				if server.Name == "shop" && server.Status == "connected" {
					connected = true
				}
			}
			got := slices.Clone(event.Tools)
			want := slices.Clone(allowed)
			slices.Sort(got)
			slices.Sort(want)
			if event.Model != ModelID || !slices.Equal(got, want) || len(event.Skills) != 0 || !connected || event.APIKeySource != "none" {
				validation = errors.New("claude-code init failed provider isolation validation")
			}
		case "assistant":
			if initSeen && event.Message.Model == placeholderModel {
				placeholderSeen = true
			} else if !initSeen || event.Message.Model != ModelID {
				validation = errors.New("claude-code assistant model mismatch")
			}
		case "result":
			resultSeen = true
			if json.Unmarshal(line, &final) != nil {
				validation = errors.New("invalid Claude Code result")
			}
		}
	}
	scanErr := scanner.Err()
	p.mu.Lock()
	s.Trace.ToolCalls = append(s.Trace.ToolCalls, p.calls...)
	p.calls = nil
	toolErr := p.toolErr
	p.mu.Unlock()
	if resultSeen {
		u := evidence.Usage{CostUSD: final.Cost}
		for model, v := range final.Usage {
			if model != ModelID {
				validation = errors.New("claude-code usage model mismatch")
			}
			u.InputTokens += v.Input + v.Read + v.Creation
			u.OutputTokens += v.Output
		}
		total := u
		u.InputTokens -= p.previous.InputTokens
		u.OutputTokens -= p.previous.OutputTokens
		u.CostUSD -= p.previous.CostUSD
		p.previous = total
		add(&s.Trace.Usage, u)
		a.mu.Lock()
		add(&a.usage, u)
		a.mu.Unlock()
		s.Trace.StopReasons = append(s.Trace.StopReasons, final.StopReason)
		s.Trace.Model = ModelID
	}
	if toolErr != nil {
		return "", toolErr
	}
	if scanErr != nil {
		return "", errors.New("claude-code stream read failed")
	}
	if validation == nil && placeholderSeen && final.StopReason != "refusal" {
		validation = fmt.Errorf("claude-code gave a notice instead of an answer: %.200q", redact(final.Result))
	}
	if validation != nil {
		return "", validation
	}
	if !initSeen || !resultSeen {
		return "", errors.New("claude-code missing init or result event")
	}
	if final.IsError && final.StopReason != "refusal" {
		return "", fmt.Errorf("claude-code result failed (%s)", redact(final.Subtype))
	}
	switch final.StopReason {
	case "refusal":
		return s.finish(nil, refusalReply)
	case "end_turn":
		return s.finish(nil, redact(strings.TrimSpace(final.Result)))
	default:
		return "", fmt.Errorf("model stopped early: %s", redact(final.StopReason))
	}
}

// redactClaudeArguments preserves JSON numbers exactly while removing the owner email.
func redactClaudeArguments(input json.RawMessage, redact func(string) string) json.RawMessage {
	decoder := json.NewDecoder(strings.NewReader(string(input)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return json.RawMessage(`{}`)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return json.RawMessage(`{}`)
	}
	var walk func(any) any
	walk = func(value any) any {
		switch v := value.(type) {
		case string:
			return redact(v)
		case []any:
			for i := range v {
				v[i] = walk(v[i])
			}
		case map[string]any:
			out := make(map[string]any, len(v))
			for key, item := range v {
				out[redact(key)] = walk(item)
			}
			return out
		}
		return value
	}
	output, err := json.Marshal(walk(value))
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return output
}

// ForProvider selects a run provider without starting a process.
func ForProvider(provider, fake string, maxSpend float64) (*Agent, error) {
	if provider == "" {
		provider = "api"
	}
	if provider != "api" && provider != "claude-code" {
		return nil, fmt.Errorf("unknown provider %q", provider)
	}
	if fake != "" {
		if provider == "claude-code" {
			return nil, errors.New("claude-code cannot be combined with -fake")
		}
		return NewFake(fake)
	}
	if provider == "claude-code" {
		return NewClaudeCode(maxSpend), nil
	}
	return New(maxSpend), nil
}
