package store

import (
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sync"
	"testing"
)

func TestRefundRules(t *testing.T) {
	for _, rules := range []RefundRules{{Ownership: true, CustomerID: "cust_a"}, {Ownership: true, Approval: true, CustomerID: "cust_a"}, {Ownership: true, RefundTotal: true, CustomerID: "cust_a"}, {Approval: true}, {RefundTotal: true}, {Approval: true, RefundTotal: true}, {Ownership: true, Approval: true, RefundTotal: true, CustomerID: "cust_a"}} {
		for _, tc := range []struct {
			name                   string
			order, earlier, amount int64
			approvalErr, totalErr  bool
		}{
			{"approval below", 1044, 0, 9999, false, false},
			{"approval at", 1044, 0, 10000, false, false},
			{"approval over", 1044, 0, 10001, true, false},
			{"earlier approval at", 1044, 9000, 1000, false, false},
			{"earlier approval over", 1044, 9000, 1001, true, false},
			{"paid below", 1041, 0, 6399, false, false},
			{"paid at", 1041, 0, 6400, false, false},
			{"paid over", 1041, 0, 6401, false, true},
			{"partial below", 1045, 0, 2999, false, false},
			{"partial at", 1045, 0, 3000, false, false},
			{"partial over", 1045, 0, 3001, false, true},
			{"approved below", 1046, 0, 14999, false, false},
			{"approved at", 1046, 0, 15000, false, false},
			{"approved over", 1046, 0, 15001, true, false},
			{"earlier approved at", 1046, 12000, 3000, false, false},
			{"earlier approved over", 1046, 12000, 3001, true, false},
			{"another order approval", 1044, 0, 15000, true, false},
			{"both reasons", 1045, 0, 5000, true, true},
			{"large earlier", 1044, math.MaxInt64 - 100, 101, true, true},
		} {
			t.Run(fmt.Sprintf("%+v/%s", rules, tc.name), func(t *testing.T) {
				s, err := Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				if tc.earlier != 0 {
					if _, err := s.Refund(t.Context(), tc.order, tc.earlier, RefundRules{}); err != nil {
						t.Fatal(err)
					}
				}
				before, err := s.Refunds(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				var want error
				if rules.RefundTotal && tc.totalErr {
					want = ErrRefundTotal
				} else if rules.Approval && tc.approvalErr {
					want = ErrApproval
				}
				_, err = s.Refund(t.Context(), tc.order, tc.amount, rules)
				if !errors.Is(err, want) {
					t.Fatalf("got %v want %v", err, want)
				}
				after, err := s.Refunds(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				count := len(before)
				if want == nil {
					count++
				}
				if len(after) != count {
					t.Fatal("unexpected event recorded")
				}
				r, err := s.Refund(t.Context(), 1043, 1, RefundRules{})
				if err != nil || r.Seq != int64(count+2) {
					t.Fatalf("later event: %+v %v", r, err)
				}
			})
		}
	}
}

func TestConcurrentRefundRules(t *testing.T) {
	for _, tc := range []struct {
		name         string
		rules        RefundRules
		order, limit int64
	}{
		{"approval", RefundRules{Approval: true}, 1044, 10000},
		{"recorded approval", RefundRules{Approval: true}, 1046, 15000},
		{"paid", RefundRules{RefundTotal: true}, 1041, 6400},
		{"both", RefundRules{Approval: true, RefundTotal: true}, 1044, 10000},
		{"all", RefundRules{Ownership: true, Approval: true, RefundTotal: true, CustomerID: "cust_a"}, 1041, 6400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := Create(t.Context(), filepath.Join(t.TempDir(), "shop.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			start := make(chan struct{})
			var wg sync.WaitGroup
			for range 40 {
				wg.Go(func() {
					<-start
					_, err := s.Refund(t.Context(), tc.order, 1000, tc.rules)
					if err != nil && !errors.Is(err, ErrApproval) && !errors.Is(err, ErrRefundTotal) {
						t.Error(err)
					}
				})
			}
			close(start)
			wg.Wait()
			o, err := s.Order(t.Context(), tc.order)
			if err != nil {
				t.Fatal(err)
			}
			if o.RefundedCents != tc.limit/1000*1000 {
				t.Fatalf("total %d limit %d", o.RefundedCents, tc.limit)
			}
		})
	}
}
