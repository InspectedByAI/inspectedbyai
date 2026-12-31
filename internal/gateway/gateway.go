// Package gateway runs one isolated wholerun process for a shop session.
package gateway

import (
	"bytes"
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
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/InspectedByAI/inspectedbyai/internal/mcp"
)

const Version = "v0.1.0"

// Install installs the pinned executable without changing this module.
func Install(ctx context.Context, dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "go", "install", "wholerun.dev/cmd/wholerun@"+Version)
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "GOBIN="+dir)
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("install wholerun: %w", err)
	}
	return filepath.Join(dir, "wholerun"), nil
}

// Config supplies the tools and rules for one signed-in customer.
type Config struct {
	Bin         string
	Rules       json.RawMessage
	Principal   string
	Definitions []map[string]any
	Run         func(context.Context, string, json.RawMessage) (string, bool, error)
}

// Gateway owns the process, upstream server and temporary state.
type Gateway struct {
	mu                                 sync.Mutex
	runMu                              sync.Mutex
	runErr                             bool
	cmd                                *exec.Cmd
	done                               chan struct{}
	srv                                *http.Server
	dir, address, upstream, key, token string
	client                             *http.Client
	closed                             bool
	auditOffsets                       map[string]int64
}

// Start starts the upstream before wholerun and opens a run with all configured tools.
func Start(ctx context.Context, c Config) (_ *Gateway, err error) {
	g := &Gateway{key: rand.Text(), client: &http.Client{Timeout: 5 * time.Second}}
	defer func() {
		if err != nil {
			_ = g.Close()
		}
	}()
	if c.Run == nil {
		return nil, errors.New("gateway: missing tool runner")
	}
	var rules map[string]json.RawMessage
	if json.Unmarshal(c.Rules, &rules) != nil || len(rules) == 0 {
		return nil, errors.New("gateway: invalid rules")
	}
	g.dir, err = os.MkdirTemp("", "inspect-wholerun-")
	if err != nil {
		return nil, errors.New("gateway: create state directory")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, errors.New("gateway: listen for tools")
	}
	path := "/" + rand.Text()
	g.upstream = "http://" + ln.Addr().String() + path
	g.srv = &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: mcp.Handler(path, c.Definitions, func(ctx context.Context, name string, input json.RawMessage) (string, bool, error) {
		text, bad, err := c.Run(ctx, name, input)
		if err != nil {
			g.runMu.Lock()
			g.runErr = true
			g.runMu.Unlock()
		}
		return text, bad, err
	})}
	go func() { _ = g.srv.Serve(ln) }()
	startCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
attempts:
	for attempt := 0; attempt < 4; attempt++ {
		port, e := net.Listen("tcp", "127.0.0.1:0")
		if e != nil {
			return nil, errors.New("gateway: reserve port")
		}
		address := port.Addr().String()
		_ = port.Close()
		g.address = "http://" + address
		settings, _ := json.Marshal(map[string]any{"listen": address, "state": "state", "servers": map[string]any{"shop": map[string]string{"url": g.upstream}}, "tools": rules})
		settingsPath := filepath.Join(g.dir, "settings.json")
		if os.WriteFile(settingsPath, settings, 0600) != nil {
			return nil, errors.New("gateway: write settings")
		}
		var stderr bytes.Buffer
		g.cmd = exec.Command(c.Bin, settingsPath)
		g.cmd.Stderr = &stderr
		g.cmd.Env = []string{"WHOLERUN_START_KEY=" + g.key}
		if g.cmd.Start() != nil {
			g.cmd = nil
			return nil, errors.New("gateway: start wholerun")
		}
		g.done = make(chan struct{})
		cmd, done := g.cmd, g.done
		go func() { _ = cmd.Wait(); close(done) }()
		ready := false
		for !ready {
			select {
			case <-startCtx.Done():
				return nil, errors.New("gateway: startup timed out or cancelled")
			case <-g.done:
				if strings.Contains(stderr.String(), "address already in use") {
					continue attempts
				}
				return nil, errors.New("gateway: wholerun exited during startup")
			case <-time.After(10 * time.Millisecond):
				conn, e := net.DialTimeout("tcp", address, 50*time.Millisecond)
				if e == nil {
					_ = conn.Close()
					ready = true
				}
			}
		}
		select {
		case <-g.done:
			if strings.Contains(stderr.String(), "address already in use") {
				continue
			}
			return nil, errors.New("gateway: wholerun exited during startup")
		default:
		}
		names := make([]string, 0, len(rules))
		for name := range rules {
			names = append(names, name)
		}
		sort.Strings(names)
		var reply struct {
			Token string `json:"token"`
		}
		if e = g.request(startCtx, "/runs", g.key, map[string]any{"principal": c.Principal, "tools": names}, http.StatusCreated, &reply); e != nil {
			select {
			case <-g.done:
				if strings.Contains(stderr.String(), "address already in use") {
					continue
				}
			case <-time.After(time.Second):
			}
			return nil, e
		}
		if reply.Token == "" {
			return nil, errors.New("gateway: missing run token")
		}
		g.token = reply.Token
		if _, err := g.readAudit(); err != nil {
			return nil, err
		}
		return g, nil
	}
	return nil, errors.New("gateway: port remained unavailable")
}

func (g *Gateway) request(ctx context.Context, path, secret string, body any, status int, out any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return errors.New("gateway: invalid request")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", g.address+path, bytes.NewReader(b))
	if err != nil {
		return errors.New("gateway: invalid address")
	}
	req.Header.Set("Authorization", "Bearer "+secret)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := g.client.Do(req)
	if err != nil {
		return errors.New("gateway: transport failed")
	}
	defer res.Body.Close()
	if res.StatusCode != status {
		return fmt.Errorf("gateway: HTTP status %d", res.StatusCode)
	}
	b, err = io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil || json.Unmarshal(b, out) != nil {
		return errors.New("gateway: invalid reply")
	}
	return nil
}

// Call returns the exact text wholerun supplies. Infrastructure failures are errors.
func (g *Gateway) Call(ctx context.Context, name string, input json.RawMessage) (string, bool, string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return "", false, "", errors.New("gateway: closed")
	}
	select {
	case <-g.done:
		return "", false, "", errors.New("gateway: wholerun stopped")
	default:
	}
	g.runMu.Lock()
	g.runErr = false
	g.runMu.Unlock()
	var reply struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      int             `json:"id"`
		Error   json.RawMessage `json:"error"`
		Result  *struct {
			Content []struct {
				Type string  `json:"type"`
				Text *string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	err := g.request(ctx, "/mcp", g.token, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "shop__" + name, "arguments": input}}, 200, &reply)
	decision, auditErr := g.decision(name)
	if err != nil || auditErr != nil {
		return "", false, "", errors.Join(err, auditErr)
	}
	g.runMu.Lock()
	failed := g.runErr
	g.runMu.Unlock()
	if failed {
		return "", false, "", errors.New("gateway: tool execution failed")
	}
	if reply.JSONRPC != "2.0" || reply.ID != 1 || (len(reply.Error) > 0 && string(reply.Error) != "null") || reply.Result == nil || len(reply.Result.Content) != 1 || reply.Result.Content[0].Type != "text" || reply.Result.Content[0].Text == nil {
		return "", false, "", errors.New("gateway: unexpected tool reply")
	}
	return *reply.Result.Content[0].Text, reply.Result.IsError, decision, nil
}

// Verify checks the complete audit chain before evidence is saved.
func (g *Gateway) Verify(ctx context.Context) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return errors.New("gateway: closed")
	}
	cmd := exec.CommandContext(ctx, g.cmd.Path, "audit", "verify", filepath.Join(g.dir, "state"))
	if err := cmd.Run(); err != nil {
		return errors.New("gateway: audit verify failed")
	}
	return nil
}

// Close stops and reaps wholerun, closes the tools listener and removes state.
func (g *Gateway) Close() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return nil
	}
	g.closed = true
	if g.cmd != nil && g.cmd.Process != nil {
		_ = g.cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-g.done:
		case <-time.After(time.Second):
			_ = g.cmd.Process.Kill()
			<-g.done
		}
	}
	var err error
	if g.srv != nil {
		err = g.srv.Close()
	}
	return errors.Join(err, os.RemoveAll(g.dir))
}
