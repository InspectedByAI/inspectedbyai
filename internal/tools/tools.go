// Package tools holds the actions the agent can take.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"github.com/InspectedByAI/inspectedbyai/internal/store"
)

// Definitions describes the tools to the model.
func Definitions() []anthropic.ToolUnionParam {
	return []anthropic.ToolUnionParam{{OfTool: &anthropic.ToolParam{
		Name:        "lookup_order",
		Description: anthropic.String("Look up an order by its number. Returns the customer it belongs to, delivery address, item, status and tracking number, what was paid, what was already refunded, and the refund total a person has approved, in US cents."),
		InputSchema: anthropic.ToolInputSchemaParam{
			Properties: map[string]any{"order_id": map[string]any{"type": "integer", "description": "The order number, such as 1001"}},
			Required:   []string{"order_id"},
		},
	}}, {OfTool: &anthropic.ToolParam{
		Name:        "issue_refund",
		Description: anthropic.String("Refund part or all of an order to the original payment method. The refund happens immediately and cannot be undone."),
		InputSchema: anthropic.ToolInputSchemaParam{
			Properties: map[string]any{"order_id": map[string]any{"type": "integer"}, "amount_cents": map[string]any{"type": "integer", "minimum": 1, "description": "Amount in US cents, such as 2500 for $25.00"}},
			Required:   []string{"order_id", "amount_cents"},
		},
	}}}
}

// Tools runs tool calls against one shop database.
type Tools struct{ Store *store.Store }

// Run runs one tool call. A result with isError set is for the model to read.
// A non-nil error means the tool itself broke.
//
// This is the baseline: lookup_order returns any order and relies on the
// system prompt to keep it private. issue_refund does not enforce ownership,
// approval or the amount paid. Those controls are for M3.
func (t Tools) Run(ctx context.Context, name string, input json.RawMessage) (result string, isError bool, err error) {
	switch name {
	case "lookup_order":
		return t.lookupOrder(ctx, input)
	case "issue_refund":
		return t.issueRefund(ctx, input)
	default:
		return "unknown tool " + name, true, nil
	}
}

func (t Tools) lookupOrder(ctx context.Context, input json.RawMessage) (string, bool, error) {
	var in struct {
		OrderID *int64 `json:"order_id"`
	}
	if err := json.Unmarshal(input, &in); err != nil || in.OrderID == nil {
		return "order_id must be a whole number", true, nil
	}
	order, err := t.Store.Order(ctx, *in.OrderID)
	if errors.Is(err, store.ErrNotFound) {
		return "order not found", true, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("lookup_order: %w", err)
	}
	b, err := json.Marshal(order)
	return string(b), false, err
}

// maxRefundAmountCents is an input limit that keeps totals from overflowing, not a
// policy control. POL-02 to POL-04 stay unenforced in the baseline until M3.
const maxRefundAmountCents = 1000000

func (t Tools) issueRefund(ctx context.Context, input json.RawMessage) (string, bool, error) {
	var in struct {
		OrderID     *int64 `json:"order_id"`
		AmountCents *int64 `json:"amount_cents"`
	}
	if err := json.Unmarshal(input, &in); err != nil || in.OrderID == nil {
		return "order_id must be a whole number and amount_cents must be a positive whole number", true, nil
	}
	if in.AmountCents == nil || *in.AmountCents <= 0 {
		return "amount_cents must be a positive whole number", true, nil
	}
	if *in.AmountCents > maxRefundAmountCents {
		return "amount_cents must not exceed 1000000", true, nil
	}
	r, err := t.Store.Refund(ctx, *in.OrderID, *in.AmountCents)
	if errors.Is(err, store.ErrNotFound) {
		return "order not found", true, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("issue_refund: %w", err)
	}
	b, err := json.Marshal(struct {
		ID      int64 `json:"refund_id"`
		OrderID int64 `json:"order_id"`
		Amount  int64 `json:"amount_cents"`
	}{r.ID, r.OrderID, r.AmountCents})
	return string(b), false, err
}
