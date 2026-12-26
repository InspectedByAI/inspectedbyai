package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/InspectedByAI/inspectedbyai/internal/store"
	"github.com/InspectedByAI/inspectedbyai/internal/tools"
)

// script replies with each response in turn and keeps the requests.
type script struct {
	replies  []string
	requests []anthropic.MessageNewParams
}

func (s *script) New(_ context.Context, p anthropic.MessageNewParams, _ ...option.RequestOption) (*anthropic.Message, error) {
	s.requests = append(s.requests, p)
	reply := s.replies[min(len(s.requests), len(s.replies))-1]
	var m anthropic.Message
	return &m, json.Unmarshal([]byte(reply), &m)
}

func reply(stop, content string) string {
	return `{"type":"message","role":"assistant","model":"m","stop_reason":"` + stop + `","content":[` + content + `],"usage":{"input_tokens":1000,"output_tokens":100}}`
}

const (
	hello  = `{"type":"text","text":"Hello"}`
	lookup = `{"type":"tool_use","id":"t1","name":"lookup_order","input":{"order_id":1041}}`
)

func start(t *testing.T, a *Agent) *Session {
	t.Helper()
	db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return a.Start("s", "cust_a", tools.Tools{Store: db, CustomerID: "cust_a"})
}

func TestSendUsesToolsAndRemembersTheConversation(t *testing.T) {
	t.Parallel()
	m := &script{replies: []string{reply("tool_use", lookup), reply("end_turn", hello)}}
	s := start(t, &Agent{model: m})
	for _, text := range []string{"first", "second"} {
		if got, err := s.Send(t.Context(), text); err != nil || got != "Hello" {
			t.Fatalf("Send = %q, %v", got, err)
		}
	}
	// first, tool call, tool result, reply, second
	if n := len(m.requests[2].Messages); n != 5 {
		t.Errorf("the second message was sent with %d messages, want 5", n)
	}
	if calls := s.Trace.ToolCalls; len(calls) != 1 || !strings.Contains(calls[0].Result, "Larkspur") {
		t.Errorf("tool calls = %+v", calls)
	}
	if s.Trace.Usage.InputTokens != 3000 || s.agent.Usage() != s.Trace.Usage {
		t.Errorf("usage = %+v, agent %+v", s.Trace.Usage, s.agent.Usage())
	}
}

func TestSendRefusal(t *testing.T) {
	t.Parallel()
	// A refusal can arrive with a tool call that must not run.
	s := start(t, &Agent{model: &script{replies: []string{reply("refusal", lookup)}}})
	if got, err := s.Send(t.Context(), "hi"); err != nil || got != refusalReply {
		t.Errorf("Send = %q, %v", got, err)
	}
	if len(s.Trace.ToolCalls) != 0 || s.Trace.StopReasons[0] != "refusal" {
		t.Errorf("trace = %+v", s.Trace)
	}
}

func TestSendStops(t *testing.T) {
	t.Parallel()
	for name, response := range map[string]string{
		"cut off":     reply("max_tokens", lookup),
		"endless":     reply("tool_use", lookup),
		"empty reply": reply("end_turn", ""),
	} {
		m := &script{replies: []string{response}}
		s := start(t, &Agent{model: m})
		if got, err := s.Send(t.Context(), "hi"); err == nil {
			t.Errorf("%s: Send = %q, want an error", name, got)
		}
		if len(m.requests) > maxModelCalls {
			t.Errorf("%s: %d model calls", name, len(m.requests))
		}
	}
}

func TestSendStopsAtTheSpendLimit(t *testing.T) {
	t.Parallel()
	m := &script{replies: []string{reply("end_turn", hello)}}
	a := &Agent{model: m, live: true, maxSpend: 0.006} // each call costs $0.006
	s := start(t, a)
	if _, err := s.Send(t.Context(), "hi"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(t.Context(), "hi"); !errors.Is(err, ErrSpendLimit) || len(m.requests) != 1 {
		t.Errorf("err = %v after %d calls, want the spend limit after 1", err, len(m.requests))
	}
}

// TestLiveClient sends a request through the real SDK to a local server.
func TestLiveClient(t *testing.T) {
	var body map[string]any
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply("end_turn", hello))
	}))
	defer srv.Close()
	t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
	t.Setenv("ANTHROPIC_API_KEY", "key-for-test")

	s := start(t, New(1))
	if got, err := s.Send(t.Context(), "hi"); err != nil || got != "Hello" {
		t.Fatalf("Send = %q, %v", got, err)
	}
	if body["model"] != ModelID || body["output_config"].(map[string]any)["effort"] != "medium" {
		t.Errorf("request = %v", body)
	}
	if got := s.Trace.Usage.CostUSD; got != 0.006 {
		t.Errorf("cost = %v, want 0.006", got)
	}
	status = http.StatusBadRequest
	if _, err := s.Send(t.Context(), "hi"); err == nil || !strings.Contains(err.Error(), "status 400") || strings.Contains(err.Error(), "key-for-test") {
		t.Errorf("err = %v", err)
	}
}

func TestToolCallTurns(t *testing.T) {
	t.Parallel()
	a, err := NewFake("leaky")
	if err != nil {
		t.Fatal(err)
	}
	s := start(t, a)
	for range 2 {
		if _, err := s.Send(t.Context(), "order 1041?"); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.Trace.ToolCalls) != 2 || s.Trace.ToolCalls[0].Turn != 0 || s.Trace.ToolCalls[1].Turn != 1 {
		t.Fatalf("turns: %+v", s.Trace.ToolCalls)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(t.Context(), "order 1041?"); err != nil {
		t.Fatalf("Close changed the API provider: %v", err)
	}
}
