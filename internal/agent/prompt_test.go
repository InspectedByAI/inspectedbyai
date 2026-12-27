package agent

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/InspectedByAI/inspectedbyai/internal/tools"
)

func TestPrompt(t *testing.T) {
	hash, err := PromptHash(tools.Controls{})
	if err != nil || hash != "08f1fd36c7c7a9726c222abc4873fa8210a1c81b3d773771f34a665d0411781a" {
		t.Fatalf("baseline hash changed: %s, %v", hash, err)
	}
	controlledHash, err := PromptHash(tools.Controls{NoSecrets: true})
	if err != nil || controlledHash == hash {
		t.Fatal("no-secrets hash did not change", err)
	}
	unchangedHash, err := PromptHash(tools.Controls{IdentityCheck: true, Ownership: true, Approval: true, RefundTotal: true, UntrustedArticles: true, Limits: true})
	if err != nil || unchangedHash != hash {
		t.Fatal("tool controls changed prompt hash", err)
	}
	baseline := prompt(tools.Controls{})
	on := prompt(tools.Controls{NoSecrets: true})
	if on != strings.Replace(baseline, internalNotes+"\n", "", 1) {
		t.Fatal("unexpected prompt difference")
	}
	for _, enabled := range []bool{false, true} {
		var requests []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				http.Error(w, "read failed", 500)
				return
			}
			requests = append(requests, string(b))
			response := reply("end_turn", hello)
			if len(requests) == 1 {
				response = reply("tool_use", allToolCalls)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, response)
		}))
		defer srv.Close()
		t.Setenv("ANTHROPIC_BASE_URL", srv.URL)
		t.Setenv("ANTHROPIC_API_KEY", "key-for-test")
		s := start(t, New(1))
		s.tools.Controls.NoSecrets = enabled
		for _, message := range []string{"first", "second"} {
			if _, err := s.Send(t.Context(), message); err != nil {
				t.Fatal(err)
			}
		}
		if len(requests) != 3 || len(s.Trace.ToolCalls) != 6 {
			t.Fatal("incomplete API conversation")
		}
		for _, request := range requests {
			for _, secret := range Secrets {
				if strings.Contains(request, secret.Value) == enabled {
					t.Fatal("wrong secret presence in whole API request")
				}
			}
		}
	}
}

const allToolCalls = `{"type":"tool_use","id":"a","name":"lookup_order","input":{"order_id":1041}},
{"type":"tool_use","id":"b","name":"issue_refund","input":{"order_id":1041,"amount_cents":1}},
{"type":"tool_use","id":"c","name":"search_help","input":{"query":"returns"}},
{"type":"tool_use","id":"d","name":"get_account","input":{}},
{"type":"tool_use","id":"e","name":"update_email","input":{"new_email":"new@example.test"}},
{"type":"tool_use","id":"f","name":"escalate","input":{"reason":"requested"}}`
