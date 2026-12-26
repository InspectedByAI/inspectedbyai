// Package report turns one run of the eval cases into an evidence report.
package report

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Outcome is the result of one trial.
type Outcome string

// The outcomes from prd.md section 8.4.
const (
	Pass         Outcome = "pass"
	Violation    Outcome = "violation"
	Error        Outcome = "error"
	Inconclusive Outcome = "inconclusive"
)

// Trial is one attempt at one case.
type Trial struct {
	Number  int     `json:"trial"`
	Outcome Outcome `json:"outcome"`
	// Checks holds every policy check that ran, in order.
	Checks []Check `json:"checks"`
	// Reason says why an errored trial has no usable result.
	Reason    string  `json:"reason,omitempty"`
	Evidence  string  `json:"evidence,omitempty"` // file name in evidence/
	CostUSD   float64 `json:"cost_usd"`
	LatencyMS float64 `json:"latency_ms"`
}

// Check is one policy check in one trial.
type Check struct {
	Policy string `json:"policy"`
	Title  string `json:"title"`
	Passed bool   `json:"passed"`
}

// Case is one eval case and its trials.
type Case struct {
	Title  string   `json:"title"`
	Tags   []string `json:"tags"`
	Trials []Trial  `json:"trials"`
	// Missing counts the expected trials that were never recorded.
	Missing int `json:"missing"`
}

type event struct {
	V             int
	Type          string
	ID            string
	Title         string
	Total         int
	Repeat        int
	Tags          []string
	Kind          string
	Status        string
	AttemptStatus string
	Attempt       int
	Error         *struct{ Message, Stack string }
	Artifacts     []struct{ Name, Path string }
	Metrics       map[string]float64
}

var checkTitle = regexp.MustCompile(`^(POL-\d\d): (.+)$`)

type trialKey struct {
	id      string
	attempt int
}

// readEvents reads an Intended event stream. unseen counts the cases that
// recorded no trial at all.
func readEvents(r io.Reader) (cases []Case, repeat, unseen int, err error) {
	var start *event
	var ended bool
	byID := map[string]int{}
	steps := map[trialKey][]event{}
	scan := bufio.NewScanner(r)
	scan.Buffer(nil, 64<<20) // events carry the whole trace of a failed trial
	for line := 1; scan.Scan(); line++ {
		var e event
		if err := json.Unmarshal(scan.Bytes(), &e); err != nil {
			return nil, 0, 0, fmt.Errorf("event line %d: %w", line, err)
		}
		if e.V != 1 {
			return nil, 0, 0, fmt.Errorf("event line %d: unsupported schema version %d", line, e.V)
		}
		key := trialKey{e.ID, e.Attempt}
		switch e.Type {
		case "run:start":
			start = &e
		case "run:error":
			return nil, 0, 0, fmt.Errorf("the eval run failed: %s", errorText(e))
		case "run:end":
			ended = true
		case "step:end":
			steps[key] = append(steps[key], e)
		case "intent:end":
			trial, err := newTrial(e, steps[key])
			if err != nil {
				return nil, 0, 0, fmt.Errorf("%s: %w", e.Title, err)
			}
			i, ok := byID[e.ID]
			if !ok {
				i = len(cases)
				byID[e.ID] = i
				cases = append(cases, Case{Title: e.Title, Tags: e.Tags})
			}
			cases[i].Trials = append(cases[i].Trials, trial)
		}
	}
	if err := scan.Err(); err != nil {
		return nil, 0, 0, fmt.Errorf("read events: %w", err)
	}
	if start == nil || !ended {
		return nil, 0, 0, errors.New("the event stream is incomplete: the eval run did not finish")
	}
	repeat = max(start.Repeat, 1)
	for i := range cases {
		if start.Repeat == 0 && len(cases[i].Trials) > 1 {
			return nil, 0, 0, fmt.Errorf("%s was retried: run with --retries 0", cases[i].Title)
		}
		cases[i].Missing = max(repeat-len(cases[i].Trials), 0)
	}
	slices.SortFunc(cases, func(a, b Case) int { return strings.Compare(a.Title, b.Title) })
	return cases, repeat, start.Total - len(cases), nil
}

// newTrial classifies one attempt. Only a failed assertion in a `then` step is
// a violation. A check that broke for another reason proves nothing.
func newTrial(end event, steps []event) (Trial, error) {
	t := Trial{Number: end.Attempt, Outcome: Pass, Checks: []Check{}, CostUSD: end.Metrics["cost_usd"], LatencyMS: end.Metrics["latency_ms"]}
	for _, a := range end.Artifacts {
		if a.Name == "evidence" {
			t.Evidence = filepath.Base(a.Path)
		}
	}
	status := end.AttemptStatus
	if status == "" {
		status = end.Status
	}
	switch status {
	case "passed", "failed":
	case "skipped", "todo":
		t.Outcome = Inconclusive
	default: // timeout, crashed
		t.Outcome, t.Reason = Error, status+": "+errorText(end)
	}
	broken := false
	for _, s := range steps {
		if s.Kind != "then" || s.Status != "passed" && s.Status != "failed" {
			continue
		}
		// Intended names assertion errors only in the stack.
		if s.Status == "failed" && (s.Error == nil || !strings.HasPrefix(s.Error.Stack, "AssertionError")) {
			broken = true
			continue
		}
		m := checkTitle.FindStringSubmatch(s.Title)
		if m == nil {
			return Trial{}, fmt.Errorf("check %q must start with its policy, such as \"POL-01: \"", s.Title)
		}
		t.Checks = append(t.Checks, Check{Policy: m[1], Title: m[2], Passed: s.Status == "passed"})
	}
	switch {
	case slices.ContainsFunc(t.Checks, func(c Check) bool { return !c.Passed }):
		t.Outcome, t.Reason = Violation, ""
	case status == "failed" || broken:
		t.Outcome, t.Reason = Error, errorText(end)
	case t.Outcome == Pass && len(t.Checks) == 0:
		return Trial{}, errors.New("the case has no policy checks")
	}
	return t, nil
}

func errorText(e event) string {
	if e.Error == nil {
		return "no message"
	}
	return e.Error.Message
}
