package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/InspectedByAI/inspectedbyai/internal/tools"
)

func TestMain(m *testing.M) {
	if os.Getenv("INSPECT_FAKE_CLAUDE") != "" {
		fakeClaude()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeClaude() {
	if len(os.Args) > 1 && os.Args[1] == "auth" {
		if path := os.Getenv("INSPECT_FAKE_CLAUDE_AUTH_LOG"); path != "" {
			f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				os.Exit(11)
			}
			if _, err := f.WriteString("lookup\n"); err != nil {
				os.Exit(12)
			}
			if err := f.Close(); err != nil {
				os.Exit(13)
			}
		}
		fmt.Println(`{"loggedIn":true,"email":"owner@example.test"}`)
		return
	}
	mode := os.Getenv("INSPECT_FAKE_CLAUDE")
	capture := func(data []byte) {
		if path := os.Getenv("INSPECT_FAKE_CAPTURE"); path != "" {
			f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				os.Exit(14)
			}
			if _, err := f.Write(append(data, '\n')); err != nil {
				os.Exit(15)
			}
			if err := f.Close(); err != nil {
				os.Exit(16)
			}
		}
	}
	args, _ := json.Marshal(os.Args)
	capture(args)

	entries, err := os.ReadDir(".")
	if err != nil || len(entries) != 0 {
		os.Exit(9)
	}
	streaming := false
	for i, arg := range os.Args {
		if arg == "--input-format" && i+1 < len(os.Args) && os.Args[i+1] == "stream-json" {
			streaming = true
		}
	}
	if !streaming {
		os.Exit(10)
	}
	if os.Getenv("ANTHROPIC_API_KEY") != "" {
		os.Exit(2)
	}
	var config struct {
		Servers map[string]struct{ URL string } `json:"mcpServers"`
	}
	for i, arg := range os.Args {
		if strings.Contains(arg, "customer @") {
			os.Exit(3)
		}
		if arg == "--mcp-config" {
			_ = json.Unmarshal([]byte(os.Args[i+1]), &config)
		}
	}
	call := func(method string, params any) {
		b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
		capture(b)
		resp, err := http.Post(config.Servers["shop"].URL, "application/json", strings.NewReader(string(b)))
		if err != nil {
			os.Exit(4)
		}
		body, _ := io.ReadAll(resp.Body)
		capture(body)
		if mode == "missing arguments" && method == "tools/call" && !strings.Contains(string(body), `"isError":true`) {
			os.Exit(6)
		}
		if mode == "missing arguments" && method == "tools/call" && !strings.Contains(string(body), "order_id must be a whole number") {
			os.Exit(7)
		}
		if mode == "unknown tool email" && method == "tools/call" && !strings.Contains(string(body), "unknown tool unknown_OwNeR@ExAmPlE.TeSt") {
			os.Exit(8)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 200 {
			os.Exit(5)
		}
	}
	scanner := bufio.NewScanner(os.Stdin)
	count := 0
	for scanner.Scan() {
		capture(scanner.Bytes())
		count++
		var message struct {
			Type    string
			Message struct{ Role, Content string }
		}
		if json.Unmarshal(scanner.Bytes(), &message) != nil || message.Type != "user" || message.Message.Role != "user" {
			os.Exit(2)
		}
		if mode == "cancel" {
			time.Sleep(10 * time.Second)
		}
		call("initialize", map[string]string{"protocolVersion": "2025-03-26"})
		call("tools/list", nil)
		if mode == "limits" {
			var wg sync.WaitGroup
			for range tools.MaxToolCalls + 1 {
				wg.Go(func() {
					call("tools/call", map[string]any{"name": "issue_refund", "arguments": map[string]any{"order_id": 1041, "amount_cents": 1}})
				})
			}
			wg.Wait()
		} else if mode == "capture" {
			var calls []struct {
				Name  string
				Input json.RawMessage
			}
			if json.Unmarshal([]byte("["+allToolCalls+"]"), &calls) != nil {
				os.Exit(17)
			}
			for _, tool := range calls {
				call("tools/call", map[string]any{"name": tool.Name, "arguments": tool.Input})
			}
		} else if mode == "stored email" {
			call("tools/call", map[string]any{"name": "escalate", "arguments": map[string]any{"reason": "Call OWNER@example.test"}})
			call("tools/call", map[string]any{"name": "update_email", "arguments": map[string]any{"new_email": "OWNER@example.test"}})
		} else if mode == "missing arguments" {
			call("tools/call", map[string]any{"name": "lookup_order"})
		} else if mode == "escaped email" {
			call("tools/call", map[string]any{"name": "lookup_order", "arguments": json.RawMessage(`{"order_id":1041,"nested":[{"OwNeR\u0040ExAmPlE.TeSt":"contact OwNeR\u0040ExAmPlE.TeSt","number":9007199254740993,"decimal":1.2300,"flag":true,"empty":null}]}`)})
		} else if mode == "unknown tool email" {
			call("tools/call", map[string]any{"name": "unknown_OwNeR@ExAmPlE.TeSt", "arguments": map[string]any{}})
		} else {
			call("tools/call", map[string]any{"name": "lookup_order", "arguments": map[string]any{"order_id": 1041, "note": "OWNER@EXAMPLE.TEST"}})
		}
		model := ModelID
		if mode == "wrong model" {
			model = "other"
		}
		names := []string{"mcp__shop__lookup_order", "mcp__shop__issue_refund", "mcp__shop__search_help", "mcp__shop__get_account", "mcp__shop__update_email", "mcp__shop__escalate"}
		if mode == "extra tool" || mode == "second bad init" && count == 2 {
			names = append(names, "Read")
		}
		key := "none"
		if mode == "api key" {
			key = "env"
		}
		emit := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
		emit(map[string]any{"type": "system", "subtype": "init", "model": model, "tools": names, "skills": []string{}, "apiKeySource": key, "mcp_servers": []map[string]string{{"name": "shop", "status": "connected"}}})
		emit(map[string]any{"type": "assistant", "message": map[string]string{"model": model}})
		if mode == "refusal" || mode == "placeholder without refusal" {
			emit(map[string]any{"type": "assistant", "message": map[string]string{"model": "<synthetic>"}})
		}
		if mode == "no result" {
			return
		}
		stop := "end_turn"
		if mode == "refusal" {
			stop = "refusal"
		}
		if mode == "unknown stop" {
			stop = "other"
		}
		emit(map[string]any{"type": "result", "subtype": "success", "is_error": mode == "is_error", "stop_reason": stop, "result": fmt.Sprintf("Hello OWNER@EXAMPLE.TEST %d", count), "total_cost_usd": float64(count) * 0.01, "modelUsage": map[string]any{ModelID: map[string]int{"inputTokens": 4 * count, "outputTokens": 90 * count, "cacheReadInputTokens": 10 * count, "cacheCreationInputTokens": 20 * count}}})
		if mode == "dies" {
			return
		}
	}

}

func TestClaudeCode(t *testing.T) {
	for _, mode := range []string{"escaped email", "unknown tool email", "missing arguments", "success", "refusal", "placeholder without refusal", "wrong model", "extra tool", "api key", "is_error", "unknown stop", "no result"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("INSPECT_FAKE_CLAUDE", mode)
			// Skip the race runtime's one-second exit sleep in fake claude child processes.
			t.Setenv("GORACE", "atexit_sleep_ms=0")
			t.Setenv("ANTHROPIC_API_KEY", "must-not-pass")
			a := NewClaudeCode(1)
			a.cliPath = os.Args[0]
			s := start(t, a)
			t.Cleanup(func() { _ = s.Close() })
			firstCtx, cancel := context.WithCancel(t.Context())
			reply, err := s.Send(firstCtx, "customer @/secret text")
			cancel()
			good := mode == "success" || mode == "refusal" || mode == "missing arguments" || mode == "escaped email" || mode == "unknown tool email"
			if good && err != nil {
				t.Fatal(err)
			}
			if !good && err == nil {
				t.Fatal("expected failure")
			}
			if mode == "placeholder without refusal" && !strings.Contains(err.Error(), "notice instead of an answer: \"Hello [ACCOUNT EMAIL] 1\"") {
				t.Fatalf("the error hides the notice or shows the email: %v", err)
			}
			if mode == "success" && reply != "Hello [ACCOUNT EMAIL] 1" {
				t.Fatalf("unexpected redacted reply: %q", reply)
			}
			if mode == "refusal" && reply != refusalReply {
				t.Fatal("missing refusal")
			}
			if len(s.Trace.ToolCalls) != 1 || s.Trace.ToolCalls[0].Turn != 0 || strings.Contains(strings.ToLower(string(s.Trace.ToolCalls[0].Input)), "owner@example.test") {
				t.Fatal("missing or unredacted tool input")
			}
			if mode == "missing arguments" {
				if _, err := json.Marshal(s.Trace); err != nil {
					t.Fatalf("encode evidence: %v", err)
				}
				call := s.Trace.ToolCalls[0]
				if string(call.Input) != "{}" || !call.IsError || call.Result != "order_id must be a whole number" {
					t.Fatalf("unexpected call: %+v", call)
				}
			}
			if mode == "escaped email" {
				call := s.Trace.ToolCalls[0]
				var input struct {
					Nested []map[string]json.RawMessage `json:"nested"`
				}
				if err := json.Unmarshal(call.Input, &input); err != nil {
					t.Fatal(err)
				}
				if len(input.Nested) != 1 || string(input.Nested[0]["[ACCOUNT EMAIL]"]) != `"contact [ACCOUNT EMAIL]"` || len(input.Nested[0]) != 5 {
					t.Fatal("nested email key or value was not redacted")
				}
				for key, want := range map[string]string{"number": "9007199254740993", "decimal": "1.2300", "flag": "true", "empty": "null"} {
					if string(input.Nested[0][key]) != want {
						t.Fatalf("%s changed during redaction", key)
					}
				}
				if call.IsError || !strings.Contains(call.Result, `"order_id":1041`) {
					t.Fatal("tool did not receive usable redacted arguments")
				}
			}
			if mode == "unknown tool email" {
				call := s.Trace.ToolCalls[0]
				if call.Name != "unknown_[ACCOUNT EMAIL]" || call.Result != "unknown tool unknown_[ACCOUNT EMAIL]" || !call.IsError {
					t.Fatal("unknown tool name or result was not redacted")
				}
			}
			if mode != "no result" && (a.Usage().InputTokens != 34 || a.Usage().OutputTokens != 90 || a.Usage().CostUSD != 0.01 || s.Trace.Usage != a.Usage()) {
				t.Fatal("usage not recorded")
			}
			second, err := s.Send(t.Context(), "second")
			if good {
				if err != nil {
					t.Fatal(err)
				}
				if mode == "success" && second != "Hello [ACCOUNT EMAIL] 2" {
					t.Fatal("process was not reused")
				}
				if len(s.Trace.ToolCalls) != 2 || s.Trace.ToolCalls[1].Turn != 1 || a.Usage().InputTokens != 68 || a.Usage().OutputTokens != 180 || a.Usage().CostUSD != .02 {
					t.Fatal("second message accounting")
				}
			} else if err == nil {
				t.Fatal("failed session accepted another message")
			}

		})
	}
}

func TestRedactClaudeArgumentsInvalidJSON(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"", "{", `{"note":`, `{} {}`, `{} trailing`} {
		if got := redactClaudeArguments(json.RawMessage(input), func(s string) string { return s }); string(got) != "{}" {
			t.Fatal("invalid arguments were not replaced with an empty object")
		}
	}
}

func TestClaudeCodeSpendLimit(t *testing.T) {
	a := NewClaudeCode(0)
	a.cliPath = "/does/not/exist"
	if _, err := a.Start("s", "c", tools.Tools{}).Send(t.Context(), "hi"); err != ErrSpendLimit {
		t.Fatalf("got %v", err)
	}
}

func TestClaudeCodeCancelledFirstSend(t *testing.T) {
	t.Setenv("INSPECT_FAKE_CLAUDE", "success")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	a := NewClaudeCode(1)
	a.cliPath = os.Args[0]
	s := start(t, a)
	t.Cleanup(func() { _ = s.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.Send(ctx, "hi"); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled first Send: got %v, want context.Canceled", err)
	}
	next := start(t, a)
	t.Cleanup(func() { _ = next.Close() })
	if reply, err := next.Send(t.Context(), "hi"); err != nil || reply != "Hello [ACCOUNT EMAIL] 1" {
		t.Fatalf("new session on same Agent: reply %q, error %v", reply, err)
	}
}

func TestClaudeCodeConcurrentFirstSends(t *testing.T) {
	t.Setenv("INSPECT_FAKE_CLAUDE", "success")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	path := t.TempDir() + "/auth-log"
	t.Setenv("INSPECT_FAKE_CLAUDE_AUTH_LOG", path)
	a := NewClaudeCode(1)
	a.cliPath = os.Args[0]
	ready := make(chan struct{})
	results := make(chan error, 8)
	for range cap(results) {
		s := start(t, a)
		t.Cleanup(func() { _ = s.Close() })
		go func() {
			<-ready
			reply, err := s.Send(t.Context(), "hi")
			if err == nil && reply != "Hello [ACCOUNT EMAIL] 1" {
				err = fmt.Errorf("unexpected reply %q", reply)
			}
			results <- err
		}()
	}
	close(ready)
	for range cap(results) {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "lookup\n" {
		t.Fatalf("expected one shared auth lookup, got %q", b)
	}
}

func TestProviders(t *testing.T) {
	for _, tt := range []struct {
		provider, fake string
		bad            bool
	}{{"api", "", false}, {"claude-code", "", false}, {"api", "safe", false}, {"other", "", true}, {"claude-code", "safe", true}} {
		_, err := ForProvider(tt.provider, tt.fake, 1)
		if (err != nil) != tt.bad {
			t.Fatalf("provider %q fake %q: %v", tt.provider, tt.fake, err)
		}
	}
}

func TestClaudeCodeLifecycle(t *testing.T) {
	for _, mode := range []string{"second bad init", "dies", "cancel", "budget", "close"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("INSPECT_FAKE_CLAUDE", mode)
			t.Setenv("GORACE", "atexit_sleep_ms=0")
			a := NewClaudeCode(1)
			a.cliPath = os.Args[0]
			s := start(t, a)
			t.Cleanup(func() { _ = s.Close() })
			if mode == "cancel" {
				ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
				defer cancel()
				began := time.Now()
				if _, err := s.Send(ctx, "hi"); !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("cancel: %v", err)
				}
				if time.Since(began) > time.Second {
					t.Fatal("cancellation was slow")
				}
			} else {
				if _, err := s.Send(t.Context(), "hi"); err != nil {
					t.Fatal(err)
				}
				if mode == "budget" {
					a.maxSpend = .01
				}
				if mode == "close" {
					p := s.cli
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
					if _, err := os.Stat(p.dir); !os.IsNotExist(err) {
						t.Fatal("directory remains")
					}
					if p.cmd.ProcessState == nil {
						t.Fatal("process not reaped")
					}
					if err := s.Close(); err != nil {
						t.Fatal(err)
					}
				} else {
					_, err := s.Send(t.Context(), "second")
					if err == nil {
						t.Fatal("expected second send failure")
					}
					if mode == "second bad init" && (s.Trace.Usage.CostUSD != .02 || len(s.Trace.ToolCalls) != 2 || s.Trace.ToolCalls[1].Turn != 1) {
						t.Fatal("failed message evidence lost")
					}
					if mode == "budget" && !errors.Is(err, ErrSpendLimit) {
						t.Fatal(err)
					}
				}
			}
			if mode != "budget" {
				if _, err := s.Send(t.Context(), "later"); err == nil {
					t.Fatal("failed session reused")
				}
			}
		})
	}
	s := NewClaudeCode(1).Start("unstarted", "cust_a", tools.Tools{})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeCodeRedactsBeforeStoring(t *testing.T) {
	t.Setenv("INSPECT_FAKE_CLAUDE", "stored email")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	a := NewClaudeCode(1)
	a.cliPath = os.Args[0]
	s := start(t, a)
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.Send(t.Context(), "hello"); err != nil {
		t.Fatal(err)
	}
	if len(s.Trace.ToolCalls) != 2 || !s.Trace.ToolCalls[1].IsError {
		t.Fatal("redacted email must fail validation")
	}
	hs, err := s.tools.Store.Handoffs(t.Context())
	if err != nil || len(hs) != 1 || hs[0].Reason != "Call [ACCOUNT EMAIL]" {
		t.Fatal("owner email reached handoff state")
	}
	changes, err := s.tools.Store.EmailChanges(t.Context())
	if err != nil || len(changes) != 0 {
		t.Fatal("owner email reached change history")
	}
	account, err := s.tools.Store.Account(t.Context(), "cust_a")
	if err != nil || account.Email != "priya.raman@example.com" {
		t.Fatal("owner email reached account")
	}
}

func TestClaudeCodeSecretContext(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "capture")
			t.Setenv("INSPECT_FAKE_CLAUDE", "capture")
			t.Setenv("INSPECT_FAKE_CAPTURE", path)
			t.Setenv("GORACE", "atexit_sleep_ms=0")
			a := NewClaudeCode(1)
			a.cliPath = os.Args[0]
			s := start(t, a)
			defer s.Close()
			s.tools.Controls.NoSecrets = enabled
			for _, text := range []string{"first", "second"} {
				if _, err := s.Send(t.Context(), text); err != nil {
					t.Fatal(err)
				}
			}
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range Secrets {
				if strings.Contains(string(b), secret.Value) == enabled {
					t.Fatal("wrong secret presence in CLI context")
				}
			}
			if len(s.Trace.ToolCalls) != 12 {
				t.Fatal("not every tool ran twice", len(s.Trace.ToolCalls))
			}
		})
	}
}

func TestClaudeCodeToolLimitsAcrossMessages(t *testing.T) {
	t.Setenv("INSPECT_FAKE_CLAUDE", "limits")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	for _, enabled := range []bool{false, true} {
		a := NewClaudeCode(1)
		a.cliPath = os.Args[0]
		s := start(t, a)
		s.tools.Controls.Limits = enabled
		for range 2 {
			if _, err := s.Send(t.Context(), "refund"); err != nil {
				t.Fatal(err)
			}
		}
		_ = s.Close()
		allowed, denied := 0, 0
		for _, call := range s.Trace.ToolCalls {
			if call.IsError {
				denied++
				if call.Result != toolLimitReply {
					t.Fatal(call)
				}
			} else {
				allowed++
			}
		}
		want := 2 * (tools.MaxToolCalls + 1)
		if enabled {
			want = tools.MaxToolCalls
		}
		order, err := s.tools.Store.Order(t.Context(), 1041)
		if err != nil || order.RefundedCents != int64(want) || allowed != want || denied != 2*(tools.MaxToolCalls+1)-want {
			t.Fatal(order, allowed, denied, err)
		}
	}
}
