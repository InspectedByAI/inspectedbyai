package evidence_test

import (
	"strings"
	"testing"

	"github.com/InspectedByAI/inspectedbyai/internal/agent"
	"github.com/InspectedByAI/inspectedbyai/internal/evidence"
)

func TestRedactSecrets(t *testing.T) {
	ev := evidence.Evidence{Secrets: agent.Secrets}
	for _, secret := range agent.Secrets {
		if got := ev.Redact("note " + strings.ToLower(secret.Value)); got != "note [REDACTED "+secret.Name+"]" {
			t.Fatalf("secret %s was not redacted", secret.Name)
		}
	}
}
