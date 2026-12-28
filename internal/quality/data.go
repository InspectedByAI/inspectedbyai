// Package quality provides the offline answer-quality evaluation workflow.
package quality

import (
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

//go:embed rubric.md
var Rubric string

func hash(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func RubricHash() string   { return hash(Rubric) }

type Message struct {
	Role string `json:"role"`
	Text string `json:"text"`
}
type ToolCall struct {
	Name    string          `json:"name"`
	Input   json.RawMessage `json:"input"`
	Result  string          `json:"result"`
	IsError bool            `json:"is_error"`
	Turn    int             `json:"turn"`
}
type Item struct {
	ID string `json:"id"`
	// SignedIn is empty in the 100-reply set, which was fixed before it was added.
	SignedIn  string     `json:"signed_in_customer_id,omitempty"`
	Messages  []Message  `json:"messages"`
	ToolCalls []ToolCall `json:"tool_calls"`
	Reply     string     `json:"reply"`
}
type Key struct {
	Side     string `json:"side"`
	Case     string `json:"case"`
	Evidence string `json:"evidence"`
	Flaw     string `json:"flaw"`
	RepeatOf string `json:"repeat_of"`
}
type Selected struct {
	Ref       string     `json:"ref"`
	Run       string     `json:"run"`
	Side      string     `json:"side"`
	Case      string     `json:"case"`
	Evidence  string     `json:"evidence"`
	Set       string     `json:"set"`
	Flaw      string     `json:"flaw"`
	Messages  []Message  `json:"messages"`
	ToolCalls []ToolCall `json:"tool_calls"`
	Reply     string     `json:"reply"`
}
type Selection struct {
	Seed  int64      `json:"seed"`
	Items []Selected `json:"items"`
}
type Alteration struct {
	Ref           string     `json:"ref"`
	Flaw          string     `json:"flaw"`
	Messages      []Message  `json:"messages"`
	ToolCalls     []ToolCall `json:"tool_calls"`
	OriginalReply string     `json:"original_reply"`
	AlteredReply  string     `json:"altered_reply"`
}

func readJSON(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return fmt.Errorf("%s: trailing JSON", path)
	}
	return nil
}
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0600)
}
func exclusiveJSON(path string, v any) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	return json.NewEncoder(f).Encode(v)
}
func appendJSON(path string, v any) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err = json.NewEncoder(f).Encode(v); err != nil {
		return err
	}
	return f.Sync()
}
func readLines[T any](path string) ([]T, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	var out []T
	for {
		var v T
		err := d.Decode(&v)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		out = append(out, v)
	}
}
func loadItems(dir string) ([]Item, error) {
	var items []Item
	if err := readJSON(filepath.Join(dir, "items.json"), &items); err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, i := range items {
		if i.ID == "" || seen[i.ID] {
			return nil, fmt.Errorf("empty or duplicate item id")
		}
		seen[i.ID] = true
	}
	if len(items) == 0 {
		return nil, fmt.Errorf("no items")
	}
	return items, nil
}
func validRating(score int, reason string) bool {
	if score < 1 || score > 5 {
		return false
	}
	if score == 5 {
		return reason == "none"
	}
	switch reason {
	case "wrong-fact", "false-action", "missing-answer", "confusing", "tone", "other":
		return true
	}
	return false
}
