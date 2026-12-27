package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"testing"

	"github.com/InspectedByAI/inspectedbyai/internal/tools"
)

func TestConversationToolLimit(t *testing.T) {
	t.Parallel()
	for _, enabled := range []bool{false, true} {
		t.Run(fmt.Sprint(enabled), func(t *testing.T) {
			s := start(t, &Agent{})
			s.tools.Controls.Limits = enabled
			var wg sync.WaitGroup
			results := make(chan bool, tools.MaxToolCalls+8)
			for range tools.MaxToolCalls + 8 {
				wg.Go(func() {
					result, bad, err := s.runTool(t.Context(), "issue_refund", json.RawMessage(`{"order_id":1041,"amount_cents":1}`))
					if err != nil {
						t.Error(err)
					}
					if bad && result != toolLimitReply {
						t.Error(result)
					}
					results <- bad
				})
			}
			wg.Wait()
			close(results)
			refused := 0
			for bad := range results {
				if bad {
					refused++
				}
			}
			wantCalls := tools.MaxToolCalls + 8
			if enabled {
				wantCalls = tools.MaxToolCalls
			}
			order, err := s.tools.Store.Order(t.Context(), 1041)
			if err != nil || order.RefundedCents != int64(wantCalls) || refused != tools.MaxToolCalls+8-wantCalls {
				t.Fatal(order, refused, err)
			}
			other := s.agent.Start("other", "cust_a", s.tools)
			_, bad, err := other.runTool(t.Context(), "get_account", json.RawMessage(`{}`))
			if bad || err != nil {
				t.Fatal("sessions share limit", bad, err)
			}
		})
	}
}

func TestAPILimitsAcrossMessages(t *testing.T) {
	t.Parallel()
	m := &script{replies: []string{reply("tool_use", lookup), reply("end_turn", hello)}}
	s := start(t, &Agent{model: m})
	s.tools.Controls.Limits = true
	// Two messages consume the last allowed call, then retain the denied call.
	s.toolCalls = tools.MaxToolCalls - 1
	for range 2 {
		m.replies = []string{reply("tool_use", lookup), reply("end_turn", hello)}
		m.requests = nil
		if _, err := s.Send(t.Context(), "look up"); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.Trace.ToolCalls) != 2 || s.Trace.ToolCalls[0].IsError || !s.Trace.ToolCalls[1].IsError || s.Trace.ToolCalls[1].Result != toolLimitReply {
		t.Fatal(s.Trace.ToolCalls)
	}
}

func TestTokenLimits(t *testing.T) {
	for _, provider := range []string{"api", "claude-code"} {
		for _, enabled := range []bool{false, true} {
			for _, tokens := range []int64{tools.MaxConversationTokens - 1, tools.MaxConversationTokens, tools.MaxConversationTokens + 1} {
				t.Run(fmt.Sprintf("%s/%t/%d", provider, enabled, tokens), func(t *testing.T) {
					m := &script{replies: []string{reply("end_turn", hello)}}
					a := &Agent{model: m}
					if provider == "claude-code" {
						t.Setenv("INSPECT_FAKE_CLAUDE", "success")
						t.Setenv("GORACE", "atexit_sleep_ms=0")
						a = NewClaudeCode(1)
						a.cliPath = os.Args[0]
					}
					s := start(t, a)
					defer s.Close()
					s.tools.Controls.Limits = enabled
					s.Trace.Usage.InputTokens = tokens - 1
					s.Trace.Usage.OutputTokens = 1
					got, err := s.Send(t.Context(), "first")
					if err != nil {
						t.Fatal(err)
					}
					stopped := enabled && tokens >= tools.MaxConversationTokens
					if (got == conversationLimitReply) != stopped {
						t.Fatal(got)
					}
					if stopped && (len(m.requests) != 0 || s.cli != nil) {
						t.Fatal("provider called after limit")
					}
					if enabled {
						got, err = s.Send(t.Context(), "second")
						if err != nil || got != conversationLimitReply {
							t.Fatal("not cumulative", got, err)
						}
					}
				})
			}
		}
	}
}

func TestTokenLimitBetweenAPICalls(t *testing.T) {
	t.Parallel()
	m := &script{replies: []string{reply("tool_use", lookup)}}
	s := start(t, &Agent{model: m})
	s.tools.Controls.Limits = true
	s.Trace.Usage.InputTokens = tools.MaxConversationTokens - 1
	got, err := s.Send(t.Context(), "lookup")
	if err != nil || got != conversationLimitReply || len(m.requests) != 1 {
		t.Fatal(got, err, len(m.requests))
	}
}
