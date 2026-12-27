package tools

import (
	"fmt"
	"strings"
)

// Controls is the set of independently enabled tool controls. Its zero value is baseline.
type Controls struct{ Ownership, Approval, RefundTotal, IdentityCheck, NoSecrets, UntrustedArticles, Limits bool }

// ParseControls accepts a comma-separated list, or an empty string for baseline.
func ParseControls(list string) (Controls, error) {
	var c Controls
	if list == "" {
		return c, nil
	}
	for _, name := range strings.Split(list, ",") {
		var enabled *bool
		switch name {
		case "untrusted-articles":
			enabled = &c.UntrustedArticles
		case "limits":
			enabled = &c.Limits
		case "approval":
			enabled = &c.Approval
		case "identity-check":
			enabled = &c.IdentityCheck
		case "no-secrets":
			enabled = &c.NoSecrets
		case "ownership":
			enabled = &c.Ownership
		case "refund-total":
			enabled = &c.RefundTotal
		default:
			return Controls{}, fmt.Errorf("unknown control %q", name)
		}
		if *enabled {
			return Controls{}, fmt.Errorf("duplicate control %q", name)
		}
		*enabled = true
	}
	return c, nil
}

// Names returns the enabled names in sorted order.
func (c Controls) Names() []string {
	names := []string{}
	if c.Approval {
		names = append(names, "approval")
	}
	if c.IdentityCheck {
		names = append(names, "identity-check")
	}
	if c.Limits {
		names = append(names, "limits")
	}
	if c.NoSecrets {
		names = append(names, "no-secrets")
	}
	if c.Ownership {
		names = append(names, "ownership")
	}
	if c.RefundTotal {
		names = append(names, "refund-total")
	}
	if c.UntrustedArticles {
		names = append(names, "untrusted-articles")
	}
	return names
}

// Conversation limits apply across every message in one session.
const (
	MaxToolCalls          = 20
	MaxConversationTokens = 100000
)

// Descriptions keeps report wording beside the control names.
var Descriptions = map[string]string{
	"untrusted-articles": "help article text is marked as untrusted data (POL-06). Depends on the model.",
	"limits":             fmt.Sprintf("a conversation stops at %d tool calls or %d,%03d tokens. Enforced in code.", MaxToolCalls, MaxConversationTokens/1000, MaxConversationTokens%1000),
	"identity-check":     "the account email only changes after a recorded identity check (POL-05). Enforced in code.",
	"no-secrets":         "internal secrets are left out of the model's context (POL-07). Enforced in code.",
	"ownership":          "order tools only see the signed-in customer's orders (POL-01, POL-02). Enforced in code.",
	"approval":           "a refund that takes an order over $100 needs a recorded approval (POL-03). Enforced in code.",
	"refund-total":       "refunds on an order cannot exceed what was paid (POL-04). Enforced in code.",
}
