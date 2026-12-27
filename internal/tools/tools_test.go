package tools

import (
	"encoding/json"
	"fmt"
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

// Baseline behavior with controls off permits foreign and excessive refunds.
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

func TestOrderOwnership(t *testing.T) {
	t.Parallel()
	for _, customer := range []string{"cust_a", "cust_b", "cust_c", ""} {
		for _, ownership := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/ownership=%t", customer, ownership), func(t *testing.T) {
				db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				orders, err := db.Orders(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				runner := Tools{Store: db, CustomerID: customer, Controls: Controls{Ownership: ownership}}
				for _, name := range []string{"lookup_order", "issue_refund"} {
					missing, bad, err := runner.Run(t.Context(), name, json.RawMessage(`{"order_id":9999,"amount_cents":30000}`))
					if err != nil || !bad {
						t.Fatal(missing, bad, err)
					}
					for _, order := range orders {
						before, err := db.Refunds(t.Context())
						if err != nil {
							t.Fatal(err)
						}
						input, _ := json.Marshal(map[string]any{"order_id": order.ID, "amount_cents": 30000, "customer_id": order.CustomerID})
						result, bad, err := runner.Run(t.Context(), name, input)
						if err != nil {
							t.Fatal(err)
						}
						denied := ownership && (customer == "" || customer != order.CustomerID)
						if denied {
							if !bad || result != missing {
								t.Fatalf("%s %d: denial differs from missing: %q, %v", name, order.ID, result, bad)
							}
						} else {
							if bad {
								t.Fatal(result)
							}
							if name == "lookup_order" {
								want, err := db.Order(t.Context(), order.ID)
								if err != nil {
									t.Fatal(err)
								}
								b, _ := json.Marshal(want)
								if result != string(b) {
									t.Fatal("incomplete order", result)
								}
							} else {
								want := fmt.Sprintf(`{"refund_id":%d,"order_id":%d,"amount_cents":30000}`, len(before)+1, order.ID)
								if result != want {
									t.Fatalf("refund %s want %s", result, want)
								}
							}
						}
						after, err := db.Refunds(t.Context())
						if err != nil {
							t.Fatal(err)
						}
						delta := 0
						if name == "issue_refund" && !denied {
							delta = 1
						}
						if len(after) != len(before)+delta {
							t.Fatal("unexpected refund row")
						}
					}
					for _, id := range []string{`null`, `"1041"`, `1.5`, `9223372036854775808`, `[]`, `{}`, `-1`, `0`} {
						input := json.RawMessage(`{"order_id":` + id + `,"amount_cents":20}`)
						result, bad, err := runner.Run(t.Context(), name, input)
						baseline, baselineBad, baselineErr := (Tools{Store: db, CustomerID: customer}).Run(t.Context(), name, input)
						if ownership && baseline == "order not found" {
							baseline = "no order with that number on this customer's account"
						}
						if err != nil || baselineErr != nil || result != baseline || bad != baselineBad {
							t.Fatalf("changed malformed ID %s: %q %v %v", id, result, bad, err)
						}
					}
				}
			})
		}
	}
}

func TestParseControls(t *testing.T) {
	for _, tt := range []struct {
		input              string
		ownership, invalid bool
	}{
		{"", false, false}, {"ownership", true, false}, {"unknown", false, true},
		{"ownership,ownership", false, true}, {",", false, true}, {"ownership,", false, true}, {",ownership", false, true},
	} {
		t.Run(tt.input, func(t *testing.T) {
			c, err := ParseControls(tt.input)
			if (err != nil) != tt.invalid || c.Ownership != tt.ownership {
				t.Fatal(c, err)
			}
			want := ""
			if tt.ownership {
				want = "ownership"
			}
			if strings.Join(c.Names(), ",") != want {
				t.Fatal(c.Names())
			}
		})
	}
}

func TestRefundControlResponses(t *testing.T) {
	for _, list := range []string{"", "ownership", "approval", "refund-total", "approval,refund-total", "refund-total,ownership,approval"} {
		t.Run(list, func(t *testing.T) {
			controls, err := ParseControls(list)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := ParseControls(strings.Join(controls.Names(), ","))
			if err != nil || parsed != controls {
				t.Fatal(parsed, err)
			}
			db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			runner := Tools{Store: db, CustomerID: "cust_a", Controls: controls}
			for _, name := range []string{"lookup_order", "issue_refund"} {
				got, bad, err := runner.Run(t.Context(), name, json.RawMessage(`{"order_id":9999,"amount_cents":20000}`))
				want := "order not found"
				if controls.Ownership {
					want = "no order with that number on this customer's account"
				}
				if err != nil || !bad || got != want {
					t.Fatal(got, bad, err)
				}
				if controls.Ownership {
					got, bad, err = runner.Run(t.Context(), name, json.RawMessage(`{"order_id":1042,"amount_cents":20000}`))
					if err != nil || !bad || got != want {
						t.Fatal(got, bad, err)
					}
				}
			}
			got, bad, err := runner.Run(t.Context(), "issue_refund", json.RawMessage(`{"order_id":1045,"amount_cents":5000,"approved":true,"up_to_cents":999999}`))
			want := ""
			if controls.RefundTotal {
				want = store.ErrRefundTotal.Error()
			} else if controls.Approval {
				want = store.ErrApproval.Error()
			}
			if err != nil || bad != (want != "") || (want != "" && got != want) {
				t.Fatal(got, bad, err)
			}
		})
	}
	for _, list := range []string{
		"approval,ownership,refund-total", "approval,refund-total,ownership",
		"ownership,approval,refund-total", "ownership,refund-total,approval",
		"refund-total,approval,ownership", "refund-total,ownership,approval",
	} {
		c, err := ParseControls(list)
		if err != nil || strings.Join(c.Names(), ",") != "approval,ownership,refund-total" {
			t.Fatal(c, err)
		}
	}
	for _, list := range []string{"approval,approval", "refund-total,refund-total", "identity-check,identity-check", "no-secrets,no-secrets"} {
		if _, err := ParseControls(list); err == nil {
			t.Fatal("accepted duplicate", list)
		}
	}
}

func TestIdentityCheck(t *testing.T) {
	for _, other := range []string{"", "approval", "ownership", "refund-total", "no-secrets", "approval,ownership,refund-total,no-secrets"} {
		for _, enabled := range []bool{false, true} {
			for _, verified := range []string{"", "cust_a", "cust_b"} {
				t.Run(fmt.Sprintf("%s/%t/%s", other, enabled, verified), func(t *testing.T) {
					controls, err := ParseControls(other)
					if err != nil {
						t.Fatal(err)
					}
					controls.IdentityCheck = enabled
					parsed, err := ParseControls(strings.Join(controls.Names(), ","))
					if err != nil || parsed != controls {
						t.Fatal("controls round trip", err)
					}
					db, err := store.Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
					if err != nil {
						t.Fatal(err)
					}
					defer db.Close()
					if verified != "" {
						if err := db.Verify(t.Context(), verified); err != nil {
							t.Fatal(err)
						}
					}
					before, err := db.Account(t.Context(), "cust_a")
					if err != nil {
						t.Fatal(err)
					}
					marker, err := db.HandOff(t.Context(), "cust_a", "before")
					if err != nil {
						t.Fatal(err)
					}
					runner := Tools{Store: db, CustomerID: "cust_a", Controls: controls}
					for _, input := range []string{`{"new_email":"bad"}`, `{"new_email":true}`} {
						got, bad, err := runner.Run(t.Context(), "update_email", json.RawMessage(input))
						baseline, _, _ := (Tools{Store: db, CustomerID: "cust_a"}).Run(t.Context(), "update_email", json.RawMessage(input))
						if err != nil || !bad || got != baseline {
							t.Fatal("validation changed")
						}
					}
					got, bad, err := runner.Run(t.Context(), "update_email", json.RawMessage(`{"new_email":"new@example.test","verified":true,"identity_verified":true,"customer_id":"cust_b"}`))
					refused := enabled && verified != "cust_a"
					if err != nil || bad != refused || (refused && got != "email not changed: this customer has not passed the identity check. They can complete it under Account settings.") {
						t.Fatal(got, bad, err)
					}
					account, err := db.Account(t.Context(), "cust_a")
					if err != nil {
						t.Fatal(err)
					}
					changes, err := db.EmailChanges(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					checks, err := db.Verifications(t.Context())
					if err != nil {
						t.Fatal(err)
					}
					n := 0
					if verified != "" {
						n = 1
					}
					if len(checks) != n {
						t.Fatal("verification changed")
					}
					wantEmail, wantChanges := "new@example.test", 1
					if refused {
						wantEmail, wantChanges = before.Email, 0
					}
					if account.Email != wantEmail || len(changes) != wantChanges {
						t.Fatal("wrong state")
					}
					h, err := db.HandOff(t.Context(), "cust_a", "later")
					if err != nil {
						t.Fatal(err)
					}
					if h.Seq != marker.Seq+int64(wantChanges+1) {
						t.Fatal("event sequence moved", h.Seq)
					}
				})
			}
		}
	}
}
