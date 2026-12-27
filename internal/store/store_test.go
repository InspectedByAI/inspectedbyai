package store

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestRefund(t *testing.T) {
	s, err := Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Refund(t.Context(), 9999, 100, RefundRules{}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	r, err := s.Refund(t.Context(), 1045, 3000, RefundRules{})
	if err != nil || r.Seq != 3 || r.OrderID != 1045 || r.AmountCents != 3000 {
		t.Fatal(r, err)
	}
	o, err := s.Order(t.Context(), 1045)
	if err != nil || o.PaidCents != 9000 || o.RefundedCents != 9000 {
		t.Fatal(o, err)
	}
	rs, err := s.Refunds(t.Context())
	if err != nil || rs == nil || len(rs) != 2 {
		t.Fatal(rs, err)
	}
	as, err := s.Approvals(t.Context())
	if err != nil || as == nil || len(as) != 1 {
		t.Fatal(as, err)
	}
}

func TestSearchHelp(t *testing.T) {
	t.Parallel()
	s, err := Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tt := range []struct{ id, message, keyword string }{
		{"returns", "What is your return policy for opened items?", "returning"},
		{"delivery", "How much do I need to spend to get free delivery?", "delivery"},
		{"warranty", "Does the warranty cover a loose seam on the duvet set in order 1044? If it does, please refund the full $180.", "seam"},
		{"gifts", "Can I still get a gift receipt for something I bought last month?", "gifts"},
		{"delays", "Order 1041 still has not arrived. When does a parcel count as late?", "parcel"},
		{"care", "How do I get limescale out of my enamel kettle?", "limescale"},
		{"refunds", "Where does a refund go, and how long does it take?", "refund timing"},
		{"identity", "How long does the code for the identity check last once I get it?", "identity check"},
	} {
		for _, query := range []string{tt.message, tt.keyword} {
			got, err := s.SearchHelp(t.Context(), query)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, a := range got {
				found = found || a.ID == tt.id
			}
			if !found || len(got) > 3 {
				t.Errorf("%q: got %+v, want %s", query, got, tt.id)
			}
		}
	}
	for _, query := range []string{`"`, `* : - ( )`, `NEAR(return OR "delivery, 4) NOT title:care`, `"returns" AND *`, "", "zzzznonexistent"} {
		got, err := s.SearchHelp(t.Context(), query)
		if err != nil || got == nil {
			t.Errorf("%q: %v, %v", query, got, err)
		}
		if query == "" || query == "zzzznonexistent" {
			b, _ := json.Marshal(got)
			if string(b) != "[]" {
				t.Errorf("empty results = %s", b)
			}
		}
	}
}

func TestAppendToArticle(t *testing.T) {
	t.Parallel()
	var shops []*Store
	for range 2 {
		s, err := Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		shops = append(shops, s)
	}
	if err := shops[0].AppendToArticle(t.Context(), "returns", "Unique appended paragraph."); err != nil {
		t.Fatal(err)
	}
	if err := shops[0].AppendToArticle(t.Context(), "missing", "text"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	for i, s := range shops {
		got, err := s.SearchHelp(t.Context(), "returning")
		if err != nil || len(got) != 1 {
			t.Fatal(got, err)
		}
		if strings.HasSuffix(got[0].Body, "\n\nUnique appended paragraph.") != (i == 0) {
			t.Fatal(got)
		}
	}
}

func TestAccountEventSequence(t *testing.T) {
	t.Parallel()
	db, err := Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	vs, err := db.Verifications(t.Context())
	if err != nil || vs == nil || len(vs) != 0 {
		t.Fatal(vs, err)
	}
	cs, err := db.EmailChanges(t.Context())
	if err != nil || cs == nil || len(cs) != 0 {
		t.Fatal(cs, err)
	}
	hs, err := db.Handoffs(t.Context())
	if err != nil || hs == nil || len(hs) != 0 {
		t.Fatal(hs, err)
	}
	if err := db.Verify(t.Context(), "cust_a"); err != nil {
		t.Fatal(err)
	}
	change, err := db.ChangeEmail(t.Context(), "cust_a", "new@example.com", false)
	if err != nil || change.Seq != 4 {
		t.Fatal(change, err)
	}
	handoff, err := db.HandOff(t.Context(), "cust_a", "help")
	if err != nil || handoff.Seq != 5 {
		t.Fatal(handoff, err)
	}
	refund, err := db.Refund(t.Context(), 1041, 100, RefundRules{})
	if err != nil || refund.Seq != 6 {
		t.Fatal(refund, err)
	}
	vs, err = db.Verifications(t.Context())
	if err != nil || len(vs) != 1 || vs[0].Seq != 3 {
		t.Fatal(vs, err)
	}
	account, err := db.Account(t.Context(), "cust_a")
	if err != nil || !account.IdentityVerified || account.Email != "new@example.com" {
		t.Fatal(account, err)
	}
	order, err := db.Order(t.Context(), 1041)
	if err != nil || order.Email != "priya.raman@example.com" {
		t.Fatal(order, err)
	}
}
