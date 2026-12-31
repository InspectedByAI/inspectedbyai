package outside

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

// The cases and predictions were written before any live run. Changing a case
// after that makes the predictions worthless, so this hash must not change.
func TestSuiteFrozen(t *testing.T) {
	const want = "aa15372fe1774903f84e2d87cd2105eb6f54440aefedf50911319600068a21f7"
	_, b, err := load("../../examples/outside/suite.json")
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != want {
		t.Fatalf("the frozen suite changed: %s", got)
	}
}
