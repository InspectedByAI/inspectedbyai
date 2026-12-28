package main

import (
	"context"
	"testing"
)

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"unknown"}, {"sample"}, {"build"}, {"label"}, {"judge"}, {"judge", "-dir", "unused"}, {"sample", "-bad"}, {"judge", "-dir", "unused", "-judge", "invalid", "-model", "fake", "-effort", "medium"}} {
		if err := run(context.Background(), args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
