package main

import "testing"

func TestProviderFlags(t *testing.T) {
	for _, tt := range []struct{ provider, fake string }{{"unknown", ""}, {"claude-code", "safe"}} {
		if err := run("127.0.0.1:0", false, tt.fake, 1, tt.provider, ""); err == nil {
			t.Fatal("accepted invalid provider flags")
		}
	}
}

func TestControlsFlags(t *testing.T) {
	for _, list := range []string{"unknown", "ownership,ownership", "ownership,"} {
		if err := run("127.0.0.1:0", false, "safe", 1, "api", list); err == nil {
			t.Fatalf("accepted %q", list)
		}
	}
}
