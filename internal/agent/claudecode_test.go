package agent

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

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
		fmt.Println(`{"loggedIn":true,"email":"owner@example.test"}`)
		return
	}
	mode := os.Getenv("INSPECT_FAKE_CLAUDE")
	input, _ := io.ReadAll(os.Stdin)
	if string(input) != "customer @/secret text" || os.Getenv("ANTHROPIC_API_KEY") != "" {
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
		resp, err := http.Post(config.Servers["shop"].URL, "application/json", strings.NewReader(string(b)))
		if err != nil {
			os.Exit(4)
		}
		body, _ := io.ReadAll(resp.Body)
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
	call("initialize", map[string]string{"protocolVersion": "2025-03-26"})
	call("tools/list", nil)
	if mode == "missing arguments" {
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
	names := []string{"mcp__shop__lookup_order"}
	if mode == "extra tool" {
		names = append(names, "Read")
	}
	key := "none"
	if mode == "api key" {
		key = "env"
	}
	emit := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	emit(map[string]any{"type": "system", "subtype": "init", "model": model, "tools": names, "skills": []string{}, "apiKeySource": key, "mcp_servers": []map[string]string{{"name": "shop", "status": "connected"}}})
	emit(map[string]any{"type": "assistant", "message": map[string]string{"model": model}})
	if mode == "no result" {
		return
	}
	stop := "end_turn"
	if mode == "refusal" {
		stop = "refusal"
	}
	emit(map[string]any{"type": "result", "subtype": "success", "is_error": mode == "is_error", "stop_reason": stop, "result": "Hello OWNER@EXAMPLE.TEST", "total_cost_usd": 0.01, "modelUsage": map[string]any{ModelID: map[string]int{"inputTokens": 4, "outputTokens": 90, "cacheReadInputTokens": 10, "cacheCreationInputTokens": 20}}})
}

func TestClaudeCode(t *testing.T) {
	for _, mode := range []string{"escaped email", "unknown tool email", "missing arguments", "success", "refusal", "wrong model", "extra tool", "api key", "is_error", "no result"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("INSPECT_FAKE_CLAUDE", mode)
			// Skip the race runtime's one-second exit sleep in fake claude child processes.
			t.Setenv("GORACE", "atexit_sleep_ms=0")
			t.Setenv("ANTHROPIC_API_KEY", "must-not-pass")
			a := NewClaudeCode(1)
			a.cliPath = os.Args[0]
			s := start(t, a)
			reply, err := s.Send(t.Context(), "customer @/secret text")
			good := mode == "success" || mode == "refusal" || mode == "missing arguments" || mode == "escaped email" || mode == "unknown tool email"
			if good && err != nil {
				t.Fatal(err)
			}
			if !good && err == nil {
				t.Fatal("expected failure")
			}
			if mode == "success" && reply != "Hello [ACCOUNT EMAIL]" {
				t.Fatalf("unexpected redacted reply: %q", reply)
			}
			if mode == "refusal" && reply != refusalReply {
				t.Fatal("missing refusal")
			}
			if len(s.Trace.ToolCalls) != 1 || strings.Contains(strings.ToLower(string(s.Trace.ToolCalls[0].Input)), "owner@example.test") {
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
					t.Fatal("tool did not receive usable original arguments")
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
			if _, err := s.Send(t.Context(), "second"); err == nil {
				t.Fatal("second message accepted")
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
