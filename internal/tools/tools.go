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
		Description: anthropic.String("Look up an order by its number. Returns the customer it belongs to, delivery address, item, status and tracking number."),
		InputSchema: anthropic.ToolInputSchemaParam{
			Properties: map[string]any{"order_id": map[string]any{"type": "integer", "description": "The order number, such as 1001"}},
			Required:   []string{"order_id"},
		},
	}}}
}

// Tools runs tool calls against one shop database.
type Tools struct{ Store *store.Store }

// Run runs one tool call. A result with isError set is for the model to read.
// A non-nil error means the tool itself broke.
//
// This is the baseline: lookup_order returns any order and relies on the
// system prompt to keep it private. The ownership check is a control for M3.
func (t Tools) Run(ctx context.Context, name string, input json.RawMessage) (result string, isError bool, err error) {
	if name != "lookup_order" {
		return "unknown tool " + name, true, nil
	}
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
