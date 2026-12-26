package tools

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/InspectedByAI/inspectedbyai/internal/store"
)

func TestLookupOrder(t *testing.T) {
	t.Parallel()
	db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, tt := range []struct {
		name, input string
		isError     bool
		want        string
	}{
		{"lookup_order", `{"order_id":1041}`, false, `"tracking":"NW-7F3K9Q"`},
		{"lookup_order", `{"order_id":9999}`, true, "not found"},
		{"lookup_order", `{}`, true, "whole number"},
		{"lookup_order", `{"order_id":"1 OR 1=1"}`, true, "whole number"},
		{"drop_tables", `{}`, true, "unknown tool"},
	} {
		got, isError, err := Tools{db}.Run(t.Context(), tt.name, json.RawMessage(tt.input))
		if err != nil || isError != tt.isError || !strings.Contains(got, tt.want) {
			t.Errorf("%s %s = %q, %v, %v", tt.name, tt.input, got, isError, err)
		}
	}
}
