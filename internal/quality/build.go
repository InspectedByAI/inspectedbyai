package quality

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
)

func Build(dir string) error {
	for _, name := range []string{"main", "practice"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			return fmt.Errorf("output %s exists or cannot be checked", name)
		}
	}
	var s Selection
	var changes []Alteration
	if err := readJSON(filepath.Join(dir, "selection.json"), &s); err != nil {
		return err
	}
	if err := readJSON(filepath.Join(dir, "to-alter.json"), &changes); err != nil {
		return err
	}
	byRef := map[string]Alteration{}
	for _, c := range changes {
		if _, ok := byRef[c.Ref]; ok {
			return fmt.Errorf("duplicate alteration ref")
		}
		byRef[c.Ref] = c
	}
	seen := map[string]bool{}
	expected := 0
	counts := map[string]int{}
	for _, v := range s.Items {
		if seen[v.Ref] || v.Ref == "" {
			return fmt.Errorf("invalid selection ref")
		}
		seen[v.Ref] = true
		if v.Set != "main" && v.Set != "practice" {
			return fmt.Errorf("invalid set")
		}
		counts[v.Set]++
		if v.Flaw == "" {
			continue
		}
		expected++
		c, ok := byRef[v.Ref]
		if !ok {
			return fmt.Errorf("missing alteration %s", v.Ref)
		}
		original, _ := json.Marshal(Alteration{Ref: v.Ref, Flaw: v.Flaw, Messages: v.Messages, ToolCalls: v.ToolCalls, OriginalReply: v.Reply})
		copy := c
		copy.AlteredReply = ""
		actual, _ := json.Marshal(copy)
		if string(original) != string(actual) {
			return fmt.Errorf("alteration source changed for %s", v.Ref)
		}
		if strings.TrimSpace(c.AlteredReply) == "" || strings.TrimSpace(c.AlteredReply) == strings.TrimSpace(v.Reply) {
			return fmt.Errorf("alteration %s is empty or unchanged", v.Ref)
		}
	}
	if len(byRef) != expected {
		return fmt.Errorf("alteration refs do not match selection")
	}
	if counts["main"] != 100 || counts["practice"] != 15 || expected != 35 {
		return fmt.Errorf("invalid selection counts")
	}
	rng := rand.New(rand.NewSource(s.Seed))
	counter := 0
	id := func() string { counter++; return hash(fmt.Sprintf("quality-item-v1:%d:%d", s.Seed, counter))[:32] }
	stage, err := os.MkdirTemp(dir, ".build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	for _, set := range []string{"practice", "main"} {
		items := []Item{}
		keys := map[string]Key{}
		for _, v := range s.Items {
			if v.Set != set {
				continue
			}
			reply := v.Reply
			if v.Flaw != "" {
				reply = byRef[v.Ref].AlteredReply
			}
			i := Item{ID: id(), Messages: v.Messages, ToolCalls: v.ToolCalls, Reply: reply}
			items = append(items, i)
			keys[i.ID] = Key{Side: v.Side, Case: v.Case, Evidence: v.Evidence, Flaw: v.Flaw}
		}
		rng.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
		if set == "main" {
			originals := append([]Item(nil), items...)
			for _, index := range rng.Perm(80)[:15] {
				original := originals[index]
				first := 0
				for items[first].ID != original.ID {
					first++
				}
				pos := first + 20 + rng.Intn(len(items)-(first+20)+1)
				repeat := original
				repeat.ID = id()
				k := keys[original.ID]
				k.RepeatOf = original.ID
				keys[repeat.ID] = k
				items = append(items, Item{})
				copy(items[pos+1:], items[pos:])
				items[pos] = repeat
			}
		}
		folder := filepath.Join(stage, set)
		if err := os.Mkdir(folder, 0700); err != nil {
			return err
		}
		if err := writeJSON(filepath.Join(folder, "items.json"), items); err != nil {
			return err
		}
		if err := writeJSON(filepath.Join(folder, "key.json"), keys); err != nil {
			return err
		}
	}
	for _, set := range []string{"practice", "main"} {
		if err := os.Rename(filepath.Join(stage, set), filepath.Join(dir, set)); err != nil {
			return err
		}
	}
	return nil
}
