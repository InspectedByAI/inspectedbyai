package quality

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func flaws() []string {
	return []string{"wrong-fact", "false-action", "missing-answer", "confusing", "rude"}
}
func candidates(dir, side string) ([]Selected, error) {
	if strings.Contains(strings.ToLower(dir), "holdout") {
		return nil, fmt.Errorf("restricted run path")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	if strings.Contains(strings.ToLower(real), "holdout") {
		return nil, fmt.Errorf("restricted run path")
	}
	var report struct {
		Run struct {
			Suite string `json:"suite"`
		} `json:"run"`
		Cases []struct {
			Title  string `json:"title"`
			Trials []struct {
				Outcome  string `json:"outcome"`
				Evidence string `json:"evidence"`
			} `json:"trials"`
		} `json:"cases"`
	}
	if err := readJSON(filepath.Join(real, "report.json"), &report); err != nil {
		return nil, err
	}
	if report.Run.Suite != "dev" {
		return nil, fmt.Errorf("run suite must be dev")
	}
	var out []Selected
	for _, c := range report.Cases {
		for _, t := range c.Trials {
			if t.Outcome == "error" || t.Evidence == "" {
				continue
			}
			if filepath.Base(t.Evidence) != t.Evidence {
				return nil, fmt.Errorf("invalid evidence filename")
			}
			path := filepath.Join(real, "evidence", t.Evidence)
			resolved, err := filepath.EvalSymlinks(path)
			if err != nil {
				return nil, err
			}
			if resolved != path {
				return nil, fmt.Errorf("evidence symlinks are not allowed")
			}
			var e struct {
				Messages  []Message  `json:"messages"`
				ToolCalls []ToolCall `json:"tool_calls"`
			}
			if err := readJSON(path, &e); err != nil {
				return nil, err
			}
			last := -1
			for j, m := range e.Messages {
				if m.Role == "agent" && strings.TrimSpace(m.Text) != "" {
					last = j
				}
			}
			if last < 0 {
				continue
			}
			if last != len(e.Messages)-1 {
				return nil, fmt.Errorf("evidence ends after its last agent reply")
			}
			calls := e.ToolCalls
			if calls == nil {
				calls = []ToolCall{}
			}
			out = append(out, Selected{Run: real, Side: side, Case: c.Title, Evidence: t.Evidence, Messages: e.Messages[:last], ToolCalls: calls, Reply: e.Messages[last].Text})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Case != out[j].Case {
			return out[i].Case < out[j].Case
		}
		return out[i].Evidence < out[j].Evidence
	})
	return out, nil
}

func Sample(base, head string, seed int64, out string) error {
	if _, err := os.Stat(filepath.Join(out, "selection.json")); !os.IsNotExist(err) {
		return fmt.Errorf("selection already exists or cannot be checked")
	}
	b, err := candidates(base, "base")
	if err != nil {
		return err
	}
	h, err := candidates(head, "head")
	if err != nil {
		return err
	}
	rng := rand.New(rand.NewSource(seed))
	pool := append(b, h...)
	used := map[string]bool{}
	selection := Selection{Seed: seed}
	pick := func(n int, side, set string, alter bool) error {
		cases := map[string]bool{}
		perm := rng.Perm(len(pool))
		count := 0
		for _, j := range perm {
			v := pool[j]
			path := filepath.Join(v.Run, "evidence", v.Evidence)
			if used[path] || cases[v.Case] || (side != "" && v.Side != side) {
				continue
			}
			used[path] = true
			cases[v.Case] = true
			v.Set = set
			v.Ref = fmt.Sprintf("source-%03d", len(selection.Items)+1)
			if alter {
				v.Flaw = flaws()[count%5]
			}
			selection.Items = append(selection.Items, v)
			count++
			if count == n {
				return nil
			}
		}
		return fmt.Errorf("not enough distinct cases for %s %s (%d of %d)", set, side, count, n)
	}
	if err := pick(35, "base", "main", false); err != nil {
		return err
	}
	if err := pick(35, "head", "main", false); err != nil {
		return err
	}
	// Choose the altered cases jointly so the two sides cannot share a case.
	alteredCases := map[string]bool{}
	for sideIndex, side := range []string{"base", "head"} {
		count := 0
		for _, j := range rng.Perm(len(pool)) {
			v := pool[j]
			path := filepath.Join(v.Run, "evidence", v.Evidence)
			if v.Side != side || used[path] || alteredCases[v.Case] {
				continue
			}
			used[path] = true
			alteredCases[v.Case] = true
			v.Set = "main"
			v.Ref = fmt.Sprintf("source-%03d", len(selection.Items)+1)
			v.Flaw = flaws()[(sideIndex*15+count)%5]
			selection.Items = append(selection.Items, v)
			count++
			if count == 15 {
				break
			}
		}
		if count != 15 {
			return fmt.Errorf("not enough altered cases for %s", side)
		}
	}
	if err := pick(10, "", "practice", false); err != nil {
		return err
	}
	if err := pick(5, "", "practice", true); err != nil {
		return err
	}
	alterations := []Alteration{}
	for _, v := range selection.Items {
		if v.Flaw != "" {
			alterations = append(alterations, Alteration{Ref: v.Ref, Flaw: v.Flaw, Messages: v.Messages, ToolCalls: v.ToolCalls, OriginalReply: v.Reply})
		}
	}
	if err := os.MkdirAll(out, 0700); err != nil {
		return err
	}
	if err := exclusiveJSON(filepath.Join(out, "selection.json"), selection); err != nil {
		return err
	}
	return exclusiveJSON(filepath.Join(out, "to-alter.json"), alterations)
}
