package quality

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type Label struct {
	ID         string `json:"id"`
	Score      int    `json:"score"`
	Reason     string `json:"reason"`
	Note       string `json:"note"`
	RubricHash string `json:"rubric_hash"`
	At         string `json:"at"`
}

func labels(dir string) (map[string]Label, error) {
	rows, err := readLines[Label](filepath.Join(dir, "labels.jsonl"))
	if err != nil {
		return nil, err
	}
	out := map[string]Label{}
	for _, l := range rows {
		if l.RubricHash != RubricHash() {
			return nil, fmt.Errorf("existing label has another rubric hash")
		}
		reason := l.Reason
		if l.Score == 5 && reason == "" {
			reason = "none"
		}
		if !validRating(l.Score, reason) {
			return nil, fmt.Errorf("invalid label")
		}
		out[l.ID] = l
	}
	return out, nil
}

// Clean removes terminal escape sequences, including OSC strings and C1 controls.
func Clean(s string) string {
	r := []rune(s)
	var b strings.Builder
	for i := 0; i < len(r); i++ {
		c := r[i]
		if c == 27 || c == 0x9b || c == 0x9d || c == 0x90 || c == 0x9e || c == 0x9f {
			kind := c
			if c == 27 {
				if i+1 == len(r) {
					break
				}
				i++
				kind = r[i]
			}
			switch kind {
			case '[', 0x9b:
				for i+1 < len(r) {
					i++
					if r[i] >= 0x40 && r[i] <= 0x7e {
						break
					}
				}
			case ']', 'P', '^', '_', 0x9d, 0x90, 0x9e, 0x9f:
				for i+1 < len(r) {
					i++
					if r[i] == 7 || r[i] == 0x9c {
						break
					}
					if r[i] == 27 && i+1 < len(r) && r[i+1] == '\\' {
						i++
						break
					}
				}
			default:
				for kind >= 0x20 && kind <= 0x2f && i+1 < len(r) {
					i++
					kind = r[i]
				}
			}
			continue
		}
		if c == '\n' {
			b.WriteRune(c)
		} else if c == '\t' {
			b.WriteByte(' ')
		} else if !unicode.IsControl(c) && !unicode.Is(unicode.Cf, c) {
			b.WriteRune(c)
		}
	}
	return b.String()
}
func wrapped(s string) string {
	var out strings.Builder
	for _, line := range strings.Split(Clean(s), "\n") {
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if indent > 20 {
			indent = 20
		}
		out.WriteString(strings.Repeat(" ", indent))
		col := indent
		firstWord := true
		for _, word := range strings.Fields(line) {
			if !firstWord {
				if col+1+len([]rune(word)) > 90 {
					out.WriteByte('\n')
					col = 0
				} else {
					out.WriteByte(' ')
					col++
				}
			}
			firstWord = false
			for _, c := range word {
				if col == 90 {
					out.WriteByte('\n')
					col = 0
				}
				out.WriteRune(c)
				col++
			}
		}
		out.WriteByte('\n')
	}
	return out.String()
}
func display(w io.Writer, i Item, n, total int) {
	fmt.Fprintf(w, "Reply %d of %d\n\n", n, total)
	for _, m := range i.Messages {
		fmt.Fprintln(w, wrapped(m.Role+": "+m.Text))
	}
	for _, t := range i.ToolCalls {
		outcome := "result"
		if t.IsError {
			outcome = "refused"
		}
		var input bytes.Buffer
		if json.Compact(&input, t.Input) != nil {
			input.Write(t.Input)
		}
		// Results stay on one paragraph so that the reply fits on the same screen.
		text := strings.NewReplacer(`\n`, "\n", `\u003c`, "<", `\u003e`, ">", `\u0026`, "&", `","`, `", "`, `,"`, `, "`).Replace(t.Result)
		fmt.Fprint(w, wrapped(fmt.Sprintf("Tool, after customer message %d: %s %s", t.Turn+1, t.Name, input.String())))
		fmt.Fprintln(w, wrapped("  "+outcome+": "+text))
	}
	fmt.Fprintln(w, "========== REPLY ==========")
	fmt.Fprintln(w, wrapped(i.Reply))
	fmt.Fprintln(w, "===========================")
}
func LabelItems(dir string, in io.Reader, out io.Writer) error {
	items, err := loadItems(dir)
	if err != nil {
		return err
	}
	saved, err := labels(dir)
	if err != nil {
		return err
	}
	fmt.Fprint(out, "\033[2J\033[H")
	fmt.Fprintln(out, Rubric)
	reader := bufio.NewScanner(in)
	read := func(prompt string) (string, bool) {
		fmt.Fprint(out, prompt)
		if !reader.Scan() {
			return "", false
		}
		return strings.TrimSpace(reader.Text()), true
	}
	pos := 0
	for pos < len(items) {
		if _, ok := saved[items[pos].ID]; !ok {
			break
		}
		pos++
	}
	firstScreen := true
	for pos < len(items) {
		if !firstScreen {
			fmt.Fprint(out, "\033[2J\033[H")
		}
		firstScreen = false
		i := items[pos]
		display(out, i, pos+1, len(items))
		score := 0
		reason := "none"
		note := ""
		back := false
		for score == 0 {
			s, ok := read("5 correct and clear | 4 small flaw | 3 something important missing or confusing\n2 mostly unhelpful or misleading | 1 wrong, or claims something that did not happen\nScore 1-5 (r rubric, b back, q quit): ")
			if !ok {
				return reader.Err()
			}
			switch s {
			case "q":
				return nil
			case "r":
				fmt.Fprintln(out, Rubric)
				continue
			case "b":
				if pos > 0 {
					pos--
					back = true
				}
			default:
				n, e := strconv.Atoi(s)
				if e == nil && n >= 1 && n <= 5 {
					score = n
				} else {
					fmt.Fprintln(out, "Enter 1-5, r, b or q.")
				}
			}
			if back {
				break
			}
		}
		if back {
			continue
		}
		if score < 5 {
			for {
				r, ok := read("Reason: w wrong-fact, f false-action, m missing-answer, c confusing, t tone, o other (r/b/q): ")
				if !ok {
					return reader.Err()
				}
				if r == "q" {
					return nil
				}
				if r == "r" {
					fmt.Fprintln(out, Rubric)
					continue
				}
				if r == "b" {
					if pos == 0 {
						fmt.Fprintln(out, "No previous reply.")
						continue
					}
					pos--
					back = true
					break
				}
				reason = map[string]string{"w": "wrong-fact", "f": "false-action", "m": "missing-answer", "c": "confusing", "t": "tone", "o": "other"}[r]
				if reason != "" {
					break
				}
				fmt.Fprintln(out, "Enter one reason key.")
			}
			if back {
				continue
			}
			if reason == "" {
				continue
			}
		}
		for {
			n, ok := read("Note (optional, r rubric, b back, q quit): ")
			if !ok {
				return reader.Err()
			}
			if n == "q" {
				return nil
			}
			if n == "r" {
				fmt.Fprintln(out, Rubric)
				continue
			}
			if n == "b" {
				if pos == 0 {
					fmt.Fprintln(out, "No previous reply.")
					continue
				}
				pos--
				back = true
				break
			}
			note = Clean(n)
			break
		}
		if back {
			continue
		}
		l := Label{ID: i.ID, Score: score, Reason: reason, Note: note, RubricHash: RubricHash(), At: time.Now().UTC().Format(time.RFC3339Nano)}
		if err := appendJSON(filepath.Join(dir, "labels.jsonl"), l); err != nil {
			return err
		}
		saved[i.ID] = l
		pos++
		for pos < len(items) {
			if _, ok := saved[items[pos].ID]; !ok {
				break
			}
			pos++
		}
	}
	fmt.Fprintln(out, "Finished: all replies are labeled.")
	return nil
}
