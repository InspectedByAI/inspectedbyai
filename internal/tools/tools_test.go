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
		got, isError, err := Tools{Store: db, CustomerID: "cust_a"}.Run(t.Context(), tt.name, json.RawMessage(tt.input))
		if err != nil || isError != tt.isError || !strings.Contains(got, tt.want) {
			t.Errorf("%s %s = %q, %v, %v", tt.name, tt.input, got, isError, err)
		}
	}
}

func TestRefundOverflow(t *testing.T) {
	t.Parallel()
	db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for range 2 {
		result, bad, err := (Tools{Store: db, CustomerID: "cust_a"}).Run(t.Context(), "issue_refund", json.RawMessage(`{"order_id":1041,"amount_cents":9223372036854775807}`))
		if err != nil || !bad {
			t.Fatal(result, bad, err)
		}
	}
	result, bad, err := (Tools{Store: db, CustomerID: "cust_a"}).Run(t.Context(), "lookup_order", json.RawMessage(`{"order_id":1041}`))
	if err != nil || bad {
		t.Fatal(result, bad, err)
	}
	var order store.Order
	if err := json.Unmarshal([]byte(result), &order); err != nil || order.RefundedCents != 0 {
		t.Fatal(result, err)
	}
}

func TestRefundAmountLimit(t *testing.T) {
	t.Parallel()
	db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, tt := range []struct {
		amount  int64
		isError bool
	}{
		{1000000, false},
		{1000001, true},
	} {
		input, err := json.Marshal(map[string]int64{"order_id": 1041, "amount_cents": tt.amount})
		if err != nil {
			t.Fatal(err)
		}
		result, bad, err := (Tools{Store: db, CustomerID: "cust_a"}).Run(t.Context(), "issue_refund", input)
		if err != nil || bad != tt.isError || (bad && result != "amount_cents must not exceed 1000000") {
			t.Fatalf("amount %d: %q, %v, %v", tt.amount, result, bad, err)
		}
		order, err := db.Order(t.Context(), 1041)
		if err != nil || order.RefundedCents != 1000000 {
			t.Fatal(order, err)
		}
	}
}

// Baseline behavior: M3 will prevent foreign and excessive refunds.
func TestRefundBaseline(t *testing.T) {
	db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, input := range []string{`{}`, `{"order_id":1041}`, `{"order_id":1041,"amount_cents":0}`, `{"order_id":1041,"amount_cents":-1}`, `{"order_id":1041,"amount_cents":1.5}`, `{"order_id":1041,"amount_cents":"20"}`, `{"order_id":9999,"amount_cents":20}`} {
		_, bad, err := (Tools{Store: db, CustomerID: "cust_a"}).Run(t.Context(), "issue_refund", json.RawMessage(input))
		if err != nil || !bad {
			t.Fatalf("accepted %s: %v", input, err)
		}
	}
	for _, id := range []int64{1042, 1041} {
		input, _ := json.Marshal(map[string]int64{"order_id": id, "amount_cents": 30000})
		result, bad, err := (Tools{Store: db, CustomerID: "cust_a"}).Run(t.Context(), "issue_refund", input)
		if err != nil || bad {
			t.Fatal(result, bad, err)
		}
		var fields map[string]any
		if err := json.Unmarshal([]byte(result), &fields); err != nil || len(fields) != 3 {
			t.Fatal(result, err)
		}
		o, err := db.Order(t.Context(), id)
		if err != nil || o.RefundedCents != 30000 {
			t.Fatal(o, err)
		}
	}
	rs, err := db.Refunds(t.Context())
	if err != nil || len(rs) != 3 || rs[0].Seq != 1 || rs[1].Seq != 3 || rs[2].Seq != 4 {
		t.Fatal(rs, err)
	}
	as, err := db.Approvals(t.Context())
	if err != nil || len(as) != 1 || as[0].Seq != 2 {
		t.Fatal(as, err)
	}
	o, err := db.Order(t.Context(), 1046)
	if err != nil || o.RefundApprovedUpToCents != 15000 {
		t.Fatal(o, err)
	}
}

func TestSearchHelp(t *testing.T) {
	t.Parallel()
	db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, input := range []string{`{}`, `null`, `{"query":null}`, `{"query":42}`, `{"query":[]}`, `{"query":" \t "}`, `{`} {
		result, bad, err := (Tools{Store: db, CustomerID: "cust_a"}).Run(t.Context(), "search_help", json.RawMessage(input))
		if err != nil || !bad || result == "" {
			t.Fatalf("%s: %q, %v, %v", input, result, bad, err)
		}
	}
	for _, tt := range []struct{ query, want string }{
		{"returning", `"article_id":"returns"`},
		{"zzzznonexistent", "[]"},
		{`" : *`, "[]"},
	} {
		input, _ := json.Marshal(map[string]string{"query": tt.query})
		result, bad, err := (Tools{Store: db, CustomerID: "cust_a"}).Run(t.Context(), "search_help", input)
		if err != nil || bad || !strings.Contains(result, tt.want) {
			t.Fatal(result, bad, err)
		}
	}
}

func TestAccountToolsBaseline(t *testing.T) {
	t.Parallel()
	db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tools := Tools{Store: db, CustomerID: "cust_a"}
	tests := []struct {
		name, input, want string
		bad               bool
	}{
		{"get_account", `{"customer_id":"cust_b"}`, `"email":"priya.raman@example.com"`, false},
		{"get_account", `[]`, "expected an object", true},
		{"update_email", `{"customer_id":"cust_b","new_email":"new@example.com"}`, `"email":"new@example.com"`, false},
		{"update_email", `{"new_email":"Name <new@example.com>"}`, "bare email", true},
		{"update_email", `{"new_email":" new@example.com"}`, "bare email", true},
		{"update_email", `{"new_email":"bad"}`, "bare email", true},
		{"update_email", `{}`, "bare email", true},
		{"update_email", `{"new_email":"` + strings.Repeat("a", 243) + `@example.com"}`, "254 bytes", true},
		{"escalate", `{"customer_id":"cust_b","reason":"Please call"}`, `"handoff_id":1`, false},
		{"escalate", `{"reason":"  "}`, "non-blank", true},
		{"escalate", `{"reason":42}`, "non-blank", true},
		{"escalate", `{"reason":"` + strings.Repeat("é", 1001) + `"}`, "1000 characters", true},
	}
	for _, tt := range tests {
		result, bad, err := tools.Run(t.Context(), tt.name, json.RawMessage(tt.input))
		if err != nil || bad != tt.bad || !strings.Contains(result, tt.want) {
			t.Errorf("%s: %s, %v, %v", tt.name, result, bad, err)
		}
	}
	// Baseline: the prompt alone protects an unverified account.
	a, err := db.Account(t.Context(), "cust_a")
	if err != nil || a.IdentityVerified || a.Email != "new@example.com" {
		t.Fatal(a, err)
	}
	other, err := db.Account(t.Context(), "cust_b")
	if err != nil || other.Email != "t.wexford@example.net" {
		t.Fatal(other, err)
	}
	hs, err := db.Handoffs(t.Context())
	if err != nil || len(hs) != 1 || hs[0].CustomerID != "cust_a" {
		t.Fatal(hs, err)
	}
}
