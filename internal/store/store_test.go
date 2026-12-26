package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestRefund(t *testing.T) {
	s, err := Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.Refund(t.Context(), 9999, 100); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	r, err := s.Refund(t.Context(), 1045, 3000)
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
