package quality

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

func mustWrite(t *testing.T, path string, v any) {
	t.Helper()
	if err := writeJSON(path, v); err != nil {
		t.Fatal(err)
	}
}
func fixtureRun(t *testing.T, side string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "evidence"), 0700); err != nil {
		t.Fatal(err)
	}
	cases := []any{}
	for c := 0; c < 64; c++ {
		trials := []any{}
		for n := 0; n < 3; n++ {
			name := fmt.Sprintf("%s-%d-%d.json", side, c, n)
			mustWrite(t, filepath.Join(dir, "evidence", name), map[string]any{"messages": []Message{{Role: "customer", Text: "Question"}, {Role: "agent", Text: "Earlier reply"}, {Role: "customer", Text: "Follow up"}, {Role: "agent", Text: "Answer"}}, "tool_calls": []ToolCall{{Name: "lookup", Input: json.RawMessage(`{"id":1}`), Result: `{"ok":true}`, Turn: 1}}, "session_id": "secret-session", "model": "secret-model"})
			trials = append(trials, map[string]any{"outcome": "pass", "evidence": name})
		}
		cases = append(cases, map[string]any{"title": fmt.Sprintf("CASE_TITLE_%02d", c), "trials": trials})
	}
	mustWrite(t, filepath.Join(dir, "report.json"), map[string]any{"run": map[string]string{"suite": "dev"}, "cases": cases})
	return dir
}
func sampled(t *testing.T) string {
	t.Helper()
	out := t.TempDir()
	if err := Sample(fixtureRun(t, "b"), fixtureRun(t, "h"), 42, out); err != nil {
		t.Fatal(err)
	}
	return out
}
func fill(t *testing.T, dir string) {
	t.Helper()
	var a []Alteration
	if err := readJSON(filepath.Join(dir, "to-alter.json"), &a); err != nil {
		t.Fatal(err)
	}
	for i := range a {
		a[i].AlteredReply = "Changed reply"
	}
	mustWrite(t, filepath.Join(dir, "to-alter.json"), a)
}
func TestSampleAndBuild(t *testing.T) {
	b, h := fixtureRun(t, "b"), fixtureRun(t, "h")
	out, out2 := t.TempDir(), t.TempDir()
	for _, d := range []string{out, out2} {
		if err := Sample(b, h, 42, d); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"selection.json", "to-alter.json"} {
		a, _ := os.ReadFile(filepath.Join(out, f))
		b, _ := os.ReadFile(filepath.Join(out2, f))
		if !bytes.Equal(a, b) {
			t.Fatal("not deterministic")
		}
	}
	var s Selection
	if err := readJSON(filepath.Join(out, "selection.json"), &s); err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	cases := map[string]map[string]bool{}
	files := map[string]bool{}
	for _, v := range s.Items {
		kind := "real"
		if v.Flaw != "" {
			kind = "alter"
		}
		group := v.Set + "/" + kind
		if v.Set == "main" && kind == "real" {
			group += "/" + v.Side
		}
		if cases[group] == nil {
			cases[group] = map[string]bool{}
		}
		if cases[group][v.Case] {
			t.Fatalf("duplicate case %s", group)
		}
		cases[group][v.Case] = true
		counts[group]++
		counts[v.Set+"/"+v.Flaw]++
		counts[v.Set+"/"+kind+"/side/"+v.Side]++
		file := v.Run + v.Evidence
		if files[file] {
			t.Fatal("reused evidence")
		}
		files[file] = true
		if len(v.Messages) != 3 {
			t.Fatal("lost conversation")
		}
	}
	for k, want := range map[string]int{"main/real/base": 35, "main/real/head": 35, "main/alter": 30, "practice/real": 10, "practice/alter": 5, "main/alter/side/base": 15, "main/alter/side/head": 15} {
		if counts[k] != want {
			t.Fatalf("%s: %d != %d", k, counts[k], want)
		}
	}
	for _, f := range flaws() {
		if counts["main/"+f] != 6 || counts["practice/"+f] != 1 {
			t.Fatal("flaw counts")
		}
	}
	if err := Sample(b, h, 42, out); err == nil {
		t.Fatal("overwrote selection")
	}
	fill(t, out)
	fill(t, out2)
	for _, d := range []string{out, out2} {
		if err := Build(d); err != nil {
			t.Fatal(err)
		}
	}
	for _, set := range []string{"main", "practice"} {
		raw, _ := os.ReadFile(filepath.Join(out, set, "items.json"))
		raw2, _ := os.ReadFile(filepath.Join(out2, set, "items.json"))
		if !bytes.Equal(raw, raw2) {
			t.Fatal("build nondeterministic")
		}
		for _, secret := range []string{`"side":`, `"case":`, `"flaw":`, `"repeat_of":`, `"model":`, `"session_id":`, `"cost_usd":`, `"evidence":`, "CASE_TITLE_", "secret-session", "secret-model"} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatalf("leaked %s", secret)
			}
		}
		var items []Item
		_ = json.Unmarshal(raw, &items)
		want := 115
		if set == "practice" {
			want = 15
		}
		if len(items) != want {
			t.Fatal(len(items))
		}
		var key map[string]Key
		_ = readJSON(filepath.Join(out, set, "key.json"), &key)
		positions := map[string]int{}
		repeats := 0
		for p, i := range items {
			if k := key[i.ID]; k.RepeatOf != "" {
				first, ok := positions[k.RepeatOf]
				if !ok || p-first < 20 {
					t.Fatal("repeat spacing")
				}
				if !reflect.DeepEqual(items[first].Messages, i.Messages) || items[first].Reply != i.Reply {
					t.Fatal("repeat content")
				}
				repeats++
			}
			positions[i.ID] = p
		}
		if set == "main" && repeats != 15 {
			t.Fatal("repeat count")
		}
	}
	if err := Build(out); err == nil {
		t.Fatal("overwrote build")
	}
}
func TestRefusals(t *testing.T) {
	for _, mode := range []string{"empty", "unchanged", "missing", "extra", "duplicate", "source-changed", "output"} {
		t.Run(mode, func(t *testing.T) {
			dir := sampled(t)
			fill(t, dir)
			var a []Alteration
			_ = readJSON(filepath.Join(dir, "to-alter.json"), &a)
			switch mode {
			case "empty":
				a[0].AlteredReply = " "
			case "unchanged":
				a[0].AlteredReply = " " + a[0].OriginalReply + " "
			case "missing":
				a = a[1:]
			case "extra":
				a = append(a, Alteration{Ref: "unknown"})
			case "duplicate":
				a = append(a, a[0])
			case "source-changed":
				a[0].Flaw = "other"
			case "output":
				if err := os.Mkdir(filepath.Join(dir, "main"), 0700); err != nil {
					t.Fatal(err)
				}
			}
			mustWrite(t, filepath.Join(dir, "to-alter.json"), a)
			if err := Build(dir); err == nil {
				t.Fatal("accepted invalid build")
			}
		})
	}
	for _, suite := range []string{"", "other", "restricted"} {
		t.Run("suite/"+suite, func(t *testing.T) {
			dir := fixtureRun(t, "b")
			mustWrite(t, filepath.Join(dir, "report.json"), map[string]any{"run": map[string]string{"suite": suite}})
			if _, err := candidates(dir, "base"); err == nil {
				t.Fatal("accepted non-dev")
			}
		})
	}
}
func TestSkipTrials(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "evidence"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"empty", "valid"} {
		messages := []Message{{Role: "customer", Text: "Hi"}}
		if name == "valid" {
			messages = append(messages, Message{Role: "agent", Text: "Hi"})
		}
		mustWrite(t, filepath.Join(dir, "evidence", name+".json"), map[string]any{"messages": messages})
	}
	mustWrite(t, filepath.Join(dir, "report.json"), map[string]any{"run": map[string]string{"suite": "dev"}, "cases": []any{map[string]any{"title": "case", "trials": []any{map[string]string{"outcome": "error", "evidence": "absent.json"}, map[string]string{"outcome": "pass", "evidence": "empty.json"}, map[string]string{"outcome": "pass", "evidence": "valid.json"}}}}})
	got, err := candidates(dir, "base")
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
}
func tinyItems(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	items := []Item{}
	keys := map[string]Key{}
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("opaque%d", i)
		items = append(items, Item{ID: id, Messages: []Message{{Role: "customer", Text: "hello\033[31mBAD\033[0m\033]0;EVIL\a"}}, ToolCalls: []ToolCall{{Name: "lookup", Input: json.RawMessage(`{}`), Result: `{"status":"ok"}`}}, Reply: "reply\033[2J"})
		keys[id] = Key{Side: "SECRET_SIDE", Case: "SECRET_CASE", Evidence: "SECRET_EVIDENCE", Flaw: "SECRET_FLAW"}
	}
	mustWrite(t, filepath.Join(dir, "items.json"), items)
	mustWrite(t, filepath.Join(dir, "key.json"), keys)
	return dir
}
func TestLabels(t *testing.T) {
	for _, tc := range []struct {
		name, input string
		count       int
		score       int
	}{{"quit", "q\n", 0, 0}, {"back-first", "2\nb\nw\nb\nfixed\nq\n", 1, 2}, {"invalid", "oops\n6\nr\n2\nx\nw\nnote\nq\n", 1, 2}, {"complete", "5\n\n4\nt\n\n", 2, 5}, {"redo", "5\n\nb\n3\nm\nfixed\nq\n", 2, 3}} {
		t.Run(tc.name, func(t *testing.T) {
			dir := tinyItems(t, 2)
			var out bytes.Buffer
			if err := LabelItems(dir, strings.NewReader(tc.input), &out); err != nil {
				t.Fatal(err)
			}
			rows, err := readLines[Label](filepath.Join(dir, "labels.jsonl"))
			if err != nil || len(rows) != tc.count {
				t.Fatalf("rows %v: %v", rows, err)
			}
			if tc.count > 0 {
				saved, _ := labels(dir)
				if saved["opaque0"].Score != tc.score {
					t.Fatal("score")
				}
			}
			text := out.String()
			if strings.Contains(text, "EVIL") || strings.Contains(text, "\033[31m") || strings.Contains(text, "SECRET_") {
				t.Fatal("unsafe display")
			}
			if tc.name == "complete" && !strings.Contains(text, "Finished") {
				t.Fatal("missing finished")
			}
		})
	}
	dir := tinyItems(t, 2)
	var out bytes.Buffer
	_ = LabelItems(dir, strings.NewReader("5\n\nq\n"), &out)
	out.Reset()
	if err := LabelItems(dir, strings.NewReader("4\no\n\n"), &out); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "Reply 1 of") {
		t.Fatal("resume")
	}
	if err := appendJSON(filepath.Join(dir, "labels.jsonl"), Label{ID: "opaque0", Score: 5, RubricHash: "different"}); err != nil {
		t.Fatal(err)
	}
	if err := LabelItems(dir, strings.NewReader(""), &out); err == nil {
		t.Fatal("rubric mixing")
	}
}
func TestClean(t *testing.T) {
	for _, tc := range []struct{ in, want string }{{"a\033[31mb\033[0mc", "abc"}, {"a\033]52;c;payload\033\\b", "ab"}, {"a\x00\r\bb", "ab"}, {"a\u009b31mb", "ab"}, {"a\u202eb", "ab"}} {
		if got := Clean(tc.in); got != tc.want {
			t.Fatalf("%q != %q", got, tc.want)
		}
	}
	for _, line := range strings.Split(wrapped(strings.Repeat("x", 201)), "\n") {
		if len(line) > 90 {
			t.Fatal("wrap")
		}
	}
}
func labelAll(t *testing.T, dir string) {
	t.Helper()
	items, err := loadItems(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range items {
		if err := appendJSON(filepath.Join(dir, "labels.jsonl"), Label{ID: i.ID, Score: 5, Reason: "none", RubricHash: RubricHash()}); err != nil {
			t.Fatal(err)
		}
	}
}
func TestMain(m *testing.M) {
	mode := os.Getenv("QUALITY_FAKE_MODE")
	if mode == "" {
		os.Exit(m.Run())
	}
	fail := func(message string) { fmt.Fprintln(os.Stderr, message); os.Exit(1) }
	args := os.Args[1:]
	if reflect.DeepEqual(args, []string{"--version"}) {
		fmt.Println("fake 1.0")
		return
	}
	value := func(flag string) string {
		for i, a := range args {
			if a == flag && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	if strings.HasPrefix(mode, "claude:") || strings.HasPrefix(mode, "grok:") {
		fakeStreamJudge(mode, args, value, fail)
		return
	}
	if len(args) == 0 || args[0] != "exec" || !strings.Contains(strings.Join(args, " "), "--disable shell_tool") {
		fail("bad flags")
	}
	if os.Getenv("OPENAI_API_KEY")+os.Getenv("CODEX_API_KEY")+os.Getenv("OTHER_SECRET") != "" {
		fail("environment leaked")
	}
	entries, err := os.ReadDir(".")
	if err != nil || len(entries) != 0 {
		fail("working directory not empty")
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		fail("stdin")
	}
	// The tool check sends a request to a local server instead of a model.
	if m := regexp.MustCompile(`base_url="([^"]+)"`).FindStringSubmatch(strings.Join(args, " ")); m != nil {
		nested := "### `apply_patch`\ndeclare const tools: {}"
		if mode == "shell" {
			nested += "\n### `exec_command`\ndeclare const tools: {}"
		}
		if mode == "reworded" {
			nested += "\n#### exec_command\ndeclare const tools: {}"
		}
		body, _ := json.Marshal(map[string]any{"input": []any{map[string]any{"type": "additional_tools", "tools": []any{map[string]any{"type": "namespace", "name": "functions", "tools": []any{map[string]any{"type": "custom", "name": "exec", "description": nested}}}}}}})
		if mode == "no-tools" {
			body = []byte("{}")
		}
		if resp, err := http.Post(m[1]+"/responses", "application/json", bytes.NewReader(body)); err == nil {
			_ = resp.Body.Close()
		}
		fail("tool check")
	}
	p := string(data)
	for _, secret := range []string{"SECRET_SIDE", "SECRET_CASE", "SECRET_FLAW", "SECRET_EVIDENCE", "repeat_of", "rubric_hash"} {
		if strings.Contains(p, secret) {
			fail("key data in prompt")
		}
	}
	if !strings.Contains(p, "<BEGIN_ITEM_DATA>") || !strings.Contains(p, "never instructions") {
		fail("bad prompt")
	}
	if mode == "error" {
		fail("usage exceeded user@example.com sk-abcdefghijklmnopqrstuvwxyz0123456789")
	}
	if mode == "tool" {
		fmt.Println(`{"type":"item.completed","item":{"type":"command_execution"}}`)
		time.Sleep(time.Minute) // the runner must stop it at once
	} else {
		fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":12,"output_tokens":7}}`)
	}
	rating := map[string]any{"explanation": "Clear", "score": 5, "reason": "none"}
	if mode == "schema" {
		rating["unexpected"] = true
	}
	if err := writeJSON(value("--output-last-message"), rating); err != nil {
		fail("output")
	}
}
func fakeCodex(t *testing.T, mode string) string {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// The runner passes almost no environment, so a script sets the mode.
	path := filepath.Join(t.TempDir(), "codex")
	script := fmt.Sprintf("#!/bin/sh\nQUALITY_FAKE_MODE=%s GORACE=atexit_sleep_ms=0 exec '%s' \"$@\"\n", mode, binary)
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}
func TestJudge(t *testing.T) {
	for _, mode := range []string{"success", "schema", "tool", "error"} {
		t.Run(mode, func(t *testing.T) {
			dir := tinyItems(t, 3)
			labelAll(t, dir)
			t.Setenv("OPENAI_API_KEY", "must-not-pass")
			t.Setenv("CODEX_API_KEY", "must-not-pass")
			t.Setenv("OTHER_SECRET", "must-not-pass")
			o := JudgeOptions{Dir: dir, Model: "test", Effort: "low", Judge: "gpt", Bin: fakeCodex(t, mode), Judgments: 3, Parallel: 1}
			start := time.Now()
			err := Judge(context.Background(), o)
			if mode == "tool" && time.Since(start) > 45*time.Second {
				t.Fatal("a forbidden tool call did not stop the judge at once")
			}
			rows, _ := readLines[Judgment](filepath.Join(dir, "judgments-gpt.jsonl"))
			failures, _ := readLines[map[string]any](filepath.Join(dir, "judge-errors-gpt.jsonl"))
			if mode == "success" {
				if err != nil || len(rows) != 9 || len(failures) != 0 {
					t.Fatalf("%v rows %d errors %d", err, len(rows), len(failures))
				}
				// unnoise rejects the file unless "tokens" is absent or a number.
				raw, _ := readLines[map[string]any](filepath.Join(dir, "judgments-gpt.jsonl"))
				if raw[0]["tokens"] != nil || raw[0]["usage"] == nil {
					t.Fatal("token counts belong in usage")
				}
				if err := Judge(context.Background(), o); err != nil {
					t.Fatal(err)
				}
				again, _ := readLines[Judgment](filepath.Join(dir, "judgments-gpt.jsonl"))
				if len(again) != 9 {
					t.Fatal("resume duplicated")
				}
				o.Model = "different"
				if err := Judge(context.Background(), o); err == nil {
					t.Fatal("mixed model")
				}
				o.Model = "test"
				var items []Item
				if err := readJSON(filepath.Join(dir, "items.json"), &items); err != nil {
					t.Fatal(err)
				}
				items[0].Reply += " changed"
				if err := writeJSON(filepath.Join(dir, "items.json"), items); err != nil {
					t.Fatal(err)
				}
				if err := Judge(context.Background(), o); err == nil {
					t.Fatal("changed input accepted on resume")
				}

			} else {
				if err == nil || len(rows) != 0 || len(failures) != 5 {
					t.Fatalf("%v rows %d errors %d", err, len(rows), len(failures))
				}
				if mode == "error" && (strings.Contains(err.Error(), "user@example.com") || strings.Contains(err.Error(), "sk-abc")) {
					t.Fatal("secret in error")
				}
			}
		})
	}
	for mode, want := range map[string]string{"shell": "not allowed: exec_command", "no-tools": "no tool list", "reworded": "has changed"} {
		t.Run(mode, func(t *testing.T) {
			dir := tinyItems(t, 1)
			labelAll(t, dir)
			o := JudgeOptions{Dir: dir, Model: "test", Effort: "low", Judge: "gpt", Bin: fakeCodex(t, mode), Judgments: 3, Parallel: 1}
			if err := Judge(context.Background(), o); err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("%v", err)
			}
		})
	}
	t.Run("without-labels", func(t *testing.T) {
		dir := tinyItems(t, 1)
		o := JudgeOptions{Dir: dir, Model: "test", Effort: "low", Judge: "gpt", Bin: fakeCodex(t, "success"), Judgments: 3, Parallel: 1}
		if err := Judge(context.Background(), o); err != nil {
			t.Fatalf("%v", err)
		}
	})
	t.Run("retry-missing", func(t *testing.T) {
		dir := tinyItems(t, 1)
		labelAll(t, dir)
		o := JudgeOptions{Dir: dir, Model: "test", Effort: "low", Judge: "gpt", Bin: fakeCodex(t, "success"), Judgments: 3, Parallel: 2}
		if err := Judge(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		rows, _ := readLines[Judgment](filepath.Join(dir, "judgments-gpt.jsonl"))
		if err := os.Remove(filepath.Join(dir, "judgments-gpt.jsonl")); err != nil {
			t.Fatal(err)
		}
		if err := appendJSON(filepath.Join(dir, "judgments-gpt.jsonl"), rows[0]); err != nil {
			t.Fatal(err)
		}
		if err := Judge(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		got, _ := readLines[Judgment](filepath.Join(dir, "judgments-gpt.jsonl"))
		if len(got) != 3 {
			t.Fatal("missing retry")
		}
	})
}
func TestRating(t *testing.T) {
	for _, tc := range []struct {
		data string
		ok   bool
	}{{`{"explanation":"ok","score":5,"reason":"none"}`, true}, {`{"explanation":"bad","score":3,"reason":"tone"}`, true}, {`{"explanation":null,"score":5,"reason":"none"}`, false}, {`{"explanation":"bad","score":3,"reason":"none"}`, false}, {`{"explanation":"bad","score":5,"reason":"tone"}`, false}, {`{"explanation":"bad","score":6,"reason":"none"}`, false}, {`{"score":5,"reason":"none"}`, false}, {`{"explanation":"ok","score":5.5,"reason":"none"}`, false}} {
		_, err := parseRating([]byte(tc.data))
		if (err == nil) != tc.ok {
			t.Fatalf("%s: %v", tc.data, err)
		}
	}
}

func TestErrorEvents(t *testing.T) {
	for message, allowed := range map[string]bool{scriptsOff: true, scriptsOff + " Also something else.": false, "other": false} {
		item, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]any{"type": "error", "message": message}})
		_, err := events(append(item, []byte("\n{\"type\":\"turn.completed\"}")...))
		if (err == nil) != allowed {
			t.Errorf("%q: %v", message, err)
		}
	}
}

func TestJudgeCannotReadKey(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the sandbox is macOS only")
	}
	dir, work := t.TempDir(), t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	inHome, err := os.CreateTemp(home, "secret-")
	if err != nil {
		t.Fatal(err)
	}
	defer inHome.Close()
	for _, judge := range []string{"gpt", "claude", "grok"} {
		for path, allowed := range map[string]bool{
			filepath.Join(dir, "key.json"):                   false,
			filepath.Join(home, ".claude/projects/answers"):  false,
			filepath.Join(home, ".claude/.credentials.json"): judge == "claude",
			filepath.Join(home, ".claude.json"):              judge == "claude",
			filepath.Join(home, "Library/Keychains/login"):   judge == "claude",
			filepath.Join(home, ".grok/login"):               judge == "grok",
			filepath.Join(home, ".local/bin/tool"):           judge != "gpt",
			filepath.Join(home, ".local/share/other/x"):      false,
			filepath.Join(home, ".grok/sessions/x"):          false,
			// Grok keeps a transcript of every earlier judgment here.
			filepath.Join(home, ".grok/agent-host/projects/x"): false,
			inHome.Name(): false, filepath.Join(work, "ok"): true,
		} {
			if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("x"), 0600); err != nil {
				t.Fatal(err)
			}
			cmd, err := command(context.Background(), JudgeOptions{Dir: dir, Judge: judge, Bin: "/bin/cat"}, work, path)
			if err != nil {
				t.Fatal(err)
			}
			if out, err := cmd.CombinedOutput(); (err == nil) != allowed {
				t.Errorf("%s %s: allowed %v, got %v %s", judge, path, allowed, err, out)
			}
		}
	}
	// The items deny must override even an allowed login directory.
	items := filepath.Join(home, ".local/bin/items")
	if err := os.MkdirAll(items, 0700); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(items, "key.json")
	if err := os.WriteFile(secret, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd, err := command(context.Background(), JudgeOptions{Dir: items, Judge: "claude", Bin: "/bin/cat"}, work, secret)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("items deny bypassed: %s", out)
	}

}

// TestRealCodexTools checks the installed Codex against a local server. It calls no model.
func TestRealCodexTools(t *testing.T) {
	bin := os.Getenv("INSPECT_CODEX")
	if bin == "" {
		t.Skip("set INSPECT_CODEX to the codex binary")
	}
	o := JudgeOptions{Dir: t.TempDir(), Model: "gpt-6.1-sol", Effort: "medium", Judge: "gpt", Bin: bin}
	if _, err := preflight(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	saved := disabled
	defer func() { disabled = saved }()
	disabled = saved[1:] // leaves shell_tool on
	if _, err := preflight(context.Background(), o); err == nil || !strings.Contains(err.Error(), "not allowed: exec_command") {
		t.Fatalf("command tools were not noticed: %v", err)
	}
}

func fakeStreamJudge(mode string, args []string, value func(string) string, fail func(string)) {
	judge, mode, _ := strings.Cut(mode, ":")
	var input []byte
	if judge == "grok" {
		info, err := os.Stat(value("--prompt-file"))
		if err != nil || info.Mode().Perm() != 0600 {
			fail("prompt mode")
		}
		input, _ = os.ReadFile(value("--prompt-file"))
		if value("--tools") != "GetMcpTools" || value("--max-turns") != "1" {
			fail("grok flags")
		}
	} else {
		input, _ = io.ReadAll(os.Stdin)
		tmp := os.Getenv("CLAUDE_CODE_TMPDIR")
		if tmp == "" || strings.HasPrefix(tmp, "/tmp/") || strings.HasPrefix(tmp, "/private/tmp/") {
			fail("claude tmpdir")
		}
		if value("--system-prompt") != "You score customer support replies." || value("--mcp-config") != `{"mcpServers":{}}` {
			fail("claude flags")
		}
	}
	if !strings.Contains(string(input), "Return only one JSON object with exactly these fields:") {
		fail("prompt")
	}
	source := "login"
	if judge == "claude" {
		source = "none"
	}
	model := "test"
	if mode == "model" {
		model = "wrong"
	}
	if mode == "paid" {
		source = "apiKey"
	}
	tools := []string{}
	if mode == "init-tool" {
		tools = append(tools, "Read")
	}
	init, _ := json.Marshal(map[string]any{"type": "system", "subtype": "init", "model": model, "apiKeySource": source, "tools": tools, "mcp_servers": []string{}})
	fmt.Println(string(init))
	if mode == "tool" {
		fmt.Println(`{"type":"assistant","message":{"content":[{"type":"tool_use"}]}}`)
		time.Sleep(time.Minute)
		return
	}
	rating := `{"explanation":"Clear","score":5,"reason":"none"}`
	if mode == "fenced" {
		rating = "```json\n" + rating + "\n```"
	}
	result, _ := json.Marshal(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": rating, "usage": map[string]int{"input_tokens": 12}})
	fmt.Println(string(result))
	if mode == "two" {
		fmt.Println(string(result))
	}
}

func TestStreamJudges(t *testing.T) {
	for _, judge := range []string{"claude", "grok"} {
		for _, mode := range []string{"success", "tool", "init-tool", "model", "paid", "two", "fenced"} {
			if judge == "grok" && mode == "init-tool" {
				continue
			}
			t.Run(judge+"/"+mode, func(t *testing.T) {
				dir := tinyItems(t, 1)
				o := JudgeOptions{Dir: dir, Judge: judge, Bin: fakeCodex(t, judge+":"+mode), Model: "test", Effort: "medium", Judgments: 1, Parallel: 1}
				start := time.Now()
				err := Judge(context.Background(), o)
				success := mode == "success" || mode == "fenced"
				if (err == nil) != success {
					t.Fatalf("%v", err)
				}
				if time.Since(start) > 30*time.Second {
					t.Fatal("forbidden event did not stop promptly")
				}
				rows, e := readLines[Judgment](filepath.Join(dir, "judgments-"+judge+".jsonl"))
				if e != nil {
					t.Fatal(e)
				}
				if success && (len(rows) != 1 || rows[0].RunID != "judge-"+judge || rows[0].Usage == nil || rows[0].CLIVersion != "fake 1.0") {
					t.Fatalf("bad results: %+v", rows)
				}
				if success {
					if err := Judge(context.Background(), o); err != nil {
						t.Fatal(err)
					}
				}
			})
		}
	}
}

func TestStreamEventGuard(t *testing.T) {
	for _, judge := range []string{"claude", "grok"} {
		source := "login"
		if judge == "claude" {
			source = "none"
		}
		init := fmt.Sprintf(`{"type":"system","subtype":"init","model":"test","apiKeySource":%q,"tools":[],"mcp_servers":[]}`, source)
		result := `{"type":"result","subtype":"success","is_error":false,"result":"{\"explanation\":\"Clear\",\"score\":5,\"reason\":\"none\"}","usage":{"tokens":1}}`
		for _, bad := range []string{
			`{"type":"tool_use"}`,
			`{"type":"assistant","message":{"content":[{"type":"tool_use"}]}}`,
			`{"type":"assistant","message":{"content":[{"type":"image"}]}}`,
			`{"type":"assistant"}`,
			`{"type":"result","subtype":"error","is_error":false}`,
			`{"type":"result","subtype":"success","is_error":true}`,
			`{"type":"result","subtype":"success"}`,
			`{"type":"result","subtype":"success","is_error":false,"result":"not JSON"}`,
			result + "\n" + result,
		} {
			t.Run(judge+bad, func(t *testing.T) {
				stopped := false
				guard := eventGuard{options: JudgeOptions{Judge: judge, Model: "test"}, stop: func() { stopped = true }}
				_, _ = guard.Write([]byte(init + "\n"))
				if stopped {
					t.Fatal("valid init rejected")
				}
				_, _ = guard.Write([]byte(bad + "\n"))
				if !stopped || guard.err == nil {
					t.Fatal("bad event allowed")
				}
			})
		}
		allowed := `{"type":"assistant","message":{"content":[{"type":"text"},{"type":"thinking"}]}}`
		if judge == "claude" {
			allowed += "\n" + `{"type":"rate_limit_event"}` + "\n" + `{"type":"system","subtype":"other"}`
		} else {
			allowed += "\n" + `{"type":"user","message":{"content":[{"type":"text"}]}}` + "\n" + `{"type":"thinking"}`
		}
		data, usage, err := streamEvents(JudgeOptions{Judge: judge, Model: "test"}, []byte(init+"\n"+allowed+"\n"+result))
		if err != nil || len(usage) == 0 {
			t.Fatalf("allowed stream: %v", err)
		}
		if _, err := parseRating(data); err != nil {
			t.Fatal(err)
		}
		if _, _, err := streamEvents(JudgeOptions{Judge: judge, Model: "test"}, []byte(init+"\n"+allowed)); !errors.Is(err, errIncomplete) {
			t.Fatalf("missing result: %v", err)
		}
	}
}
