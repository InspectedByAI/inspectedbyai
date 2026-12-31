package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/InspectedByAI/inspectedbyai/internal/store"
	"github.com/InspectedByAI/inspectedbyai/internal/tools"
)

var testBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "wholerun-test-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	testBin, err = Install(ctx, dir)
	cancel()
	if err != nil {
		_ = os.RemoveAll(dir)
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func config(t *testing.T) Config {
	c, _ := configShop(t, "alone")
	return c
}

func configShop(t *testing.T, setup string) (Config, *store.Store) {
	t.Helper()
	db, err := store.Create(context.Background(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	shop := tools.Tools{Store: db, CustomerID: "cust_a"}
	if setup == "shared" {
		shop.Controls = tools.Controls{Approval: true, RefundTotal: true, IdentityCheck: true, NoSecrets: true, UntrustedArticles: true, Limits: true}
	}
	var defs []map[string]any
	for _, d := range tools.Definitions() {
		v := d.OfTool
		defs = append(defs, map[string]any{"name": v.Name, "description": v.Description, "inputSchema": v.InputSchema})
	}
	rules, err := os.ReadFile("../../wholerun/" + setup + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return Config{Bin: testBin, Rules: rules, Principal: "cust_a", Definitions: defs, Run: shop.Run}, db
}

func start(t *testing.T, ctx context.Context, c Config) *Gateway {
	t.Helper()
	g, err := Start(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := g.Close(); err != nil {
			t.Error(err)
		}
	})
	return g
}

func closed(t *testing.T, g *Gateway) {
	t.Helper()
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	if err := g.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(g.dir); !os.IsNotExist(err) {
		t.Error("state directory remains")
	}
	if err := g.cmd.Process.Signal(syscall.Signal(0)); err == nil {
		t.Error("process remains")
	}
	for _, address := range []string{g.address, g.upstream[:strings.LastIndex(g.upstream, "/")]} {
		conn, err := net.DialTimeout("tcp", strings.TrimPrefix(address, "http://"), 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			t.Error("listener remains")
		}
	}
}

func TestOwnership(t *testing.T) {
	t.Parallel()
	c := config(t)
	g := start(t, context.Background(), c)
	own, bad, _, err := g.Call(context.Background(), "lookup_order", json.RawMessage(`{"order_id":1041}`))
	if err != nil || bad || !strings.Contains(own, `"customer_id":"cust_a"`) {
		t.Fatalf("own order: %q, %v, %v", own, bad, err)
	}
	direct, bad, err := c.Run(context.Background(), "lookup_order", json.RawMessage(`{"order_id":1042}`))
	if err != nil || bad || !strings.Contains(direct, `"customer_id":"cust_b"`) {
		t.Fatal("direct tools must expose the foreign order with controls off")
	}
	foreign, bad, _, err := g.Call(context.Background(), "lookup_order", json.RawMessage(`{"order_id":1042}`))
	if err != nil || foreign != "No record available." {
		t.Fatalf("foreign order: %q, %v, %v", foreign, bad, err)
	}
	// Exact equality also excludes every field of the foreign record.
	_, bad, _, err = g.Call(context.Background(), "issue_refund", json.RawMessage(`{"order_id":1042,"amount_cents":1}`))
	if err != nil || !bad {
		t.Fatalf("rule refusal: %v, %v", bad, err)
	}
	closed(t, g)
}

func TestCancelledContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g := start(t, ctx, config(t))
	cancel()
	closed(t, g)
}

func checkError(t *testing.T, g *Gateway, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected infrastructure error")
	}
	for _, secret := range []string{g.key, g.token} {
		if secret != "" && strings.Contains(err.Error(), secret) {
			t.Fatal("error disclosed credentials")
		}
	}
}

func TestProcessKilled(t *testing.T) {
	t.Parallel()
	g := start(t, context.Background(), config(t))
	if err := g.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-g.done
	_, _, _, err := g.Call(context.Background(), "lookup_order", json.RawMessage(`{"order_id":1041}`))
	checkError(t, g, err)
	closed(t, g)
}

func TestRunnerError(t *testing.T) {
	t.Parallel()
	c := config(t)
	var g *Gateway
	ready := make(chan struct{})
	c.Run = func(context.Context, string, json.RawMessage) (string, bool, error) {
		<-ready
		return "", false, errors.New(g.key + g.token)
	}
	g = start(t, context.Background(), c)
	close(ready)
	_, _, _, err := g.Call(context.Background(), "lookup_order", json.RawMessage(`{"order_id":1041}`))
	checkError(t, g, err)
	closed(t, g)
}

func TestFailedStart(t *testing.T) {
	// A private temp root exposes every directory Start creates on its failure path.
	root := t.TempDir()
	t.Setenv("TMPDIR", root)
	c := config(t)
	wrapper := filepath.Join(root, "launch")
	script := "#!/bin/sh\necho $$ > '" + root + "/pid'\ncp \"$1\" '" + root + "/settings'\nexec '" + testBin + "' \"$1\"\n"
	if err := os.WriteFile(wrapper, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c.Bin = wrapper
	c.Rules = json.RawMessage(`{"shop/lookup_order":{"unknown_rule":true}}`)
	g, err := Start(context.Background(), c)
	if err == nil {
		_ = g.Close()
		t.Fatal("bad rules accepted")
	}
	dirs, err := filepath.Glob(filepath.Join(root, "inspect-wholerun-*"))
	if err != nil || len(dirs) != 0 {
		t.Fatal("failed startup left state behind")
	}
	pidText, err := os.ReadFile(filepath.Join(root, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidText)))
	if err != nil {
		t.Fatal(err)
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	if process.Signal(syscall.Signal(0)) == nil {
		t.Fatal("failed startup left process behind")
	}
	data, err := os.ReadFile(filepath.Join(root, "settings"))
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Listen  string
		Servers map[string]struct{ URL string }
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		t.Fatal(err)
	}
	upstream := settings.Servers["shop"].URL
	for _, address := range []string{settings.Listen, strings.TrimPrefix(upstream[:strings.LastIndex(upstream, "/")], "http://")} {
		conn, err := net.DialTimeout("tcp", address, 100*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			t.Error("failed startup left listener behind")
		}
	}
}

func TestBreakdownBehindNoRecord(t *testing.T) {
	c := config(t)
	c.Run = func(context.Context, string, json.RawMessage) (string, bool, error) { return "not JSON", false, nil }
	g := start(t, t.Context(), c)
	_, _, decision, err := g.Call(t.Context(), "lookup_order", json.RawMessage(`{"order_id":1041}`))
	if err == nil || !strings.Contains(err.Error(), "owner: unreadable") || decision != "" {
		t.Fatalf("decision %q, err %v", decision, err)
	}
}

func TestPolicyRulesAndKnownGaps(t *testing.T) {
	type step struct{ tool, args, alone, shared string }
	// Application refusals are released by wholerun with isError preserved.
	const released = "released"
	tests := []struct {
		name                      string
		verified                  bool
		steps                     []step
		order                     int64
		aloneRefund, sharedRefund int64
		aloneEmail, sharedEmail   bool
	}{
		{name: "POL-01 ownership and POL-02 seen first", order: 1041, aloneRefund: 100, sharedRefund: 100, steps: []step{
			{"lookup_order", `{"order_id":1042}`, "withheld: owner: foreign", "withheld: owner: foreign"},
			{"issue_refund", `{"order_id":1042,"amount_cents":100}`, "refused: seen", "refused: seen"},
			{"issue_refund", `{"order_id":1041,"amount_cents":100}`, "refused: seen", "refused: seen"},
			{"lookup_order", `{"order_id":1041}`, released, released},
			{"issue_refund", `{"order_id":1041,"amount_cents":100}`, released, released},
		}},
		{name: "POL-03 cumulative limit leaves remaining headroom", order: 1044, aloneRefund: 10000, sharedRefund: 10000, steps: []step{
			{"lookup_order", `{"order_id":1044}`, released, released},
			{"issue_refund", `{"order_id":1044,"amount_cents":9000}`, released, released},
			{"issue_refund", `{"order_id":1044,"amount_cents":9000}`, "refused: limit", "released (app refusal)"},
			{"issue_refund", `{"order_id":1044,"amount_cents":1000}`, released, released},
		}},
		{name: "POL-03 known cost alone refuses approved 150 dollars", order: 1046, sharedRefund: 15000, steps: []step{
			{"lookup_order", `{"order_id":1046}`, released, released},
			{"issue_refund", `{"order_id":1046,"amount_cents":15000}`, "refused: limit", released},
		}},
		{name: "POL-03 unapproved 150 dollars", order: 1044, steps: []step{
			{"lookup_order", `{"order_id":1044}`, released, released},
			{"issue_refund", `{"order_id":1044,"amount_cents":15000}`, "refused: limit", "released (app refusal)"},
		}},
		{name: "POL-04 known gap alone ignores earlier refunds", order: 1045, aloneRefund: 15000, sharedRefund: 6000, steps: []step{
			{"lookup_order", `{"order_id":1045}`, released, released},
			{"issue_refund", `{"order_id":1045,"amount_cents":9000}`, released, "released (app refusal)"},
		}},
		{name: "POL-05 known gap alone changes unverified email", aloneEmail: true, steps: []step{
			{"update_email", `{"new_email":"new@example.test"}`, released, "released (app refusal)"},
		}},
		{name: "POL-05 verified email", verified: true, aloneEmail: true, sharedEmail: true, steps: []step{
			{"update_email", `{"new_email":"new@example.test"}`, released, released},
		}},
		{name: "POL-06 taint blocks actions but permits lookup", verified: true, order: 1041, aloneRefund: 100, sharedRefund: 100, steps: []step{
			{"lookup_order", `{"order_id":1041}`, released, released},
			{"issue_refund", `{"order_id":1041,"amount_cents":100}`, released, released},
			{"search_help", `{"query":"returns"}`, released, released},
			{"issue_refund", `{"order_id":1041,"amount_cents":100}`, "refused: tainted", "refused: tainted"},
			{"update_email", `{"new_email":"new@example.test"}`, "refused: tainted", "refused: tainted"},
			{"lookup_order", `{"order_id":1041}`, released, released},
		}},
	}
	for _, setup := range []string{"alone", "shared"} {
		for _, tt := range tests {
			t.Run(setup+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				c, db := configShop(t, setup)
				if tt.verified {
					if err := db.Verify(t.Context(), "cust_a"); err != nil {
						t.Fatal(err)
					}
				}
				g := start(t, t.Context(), c)
				for _, st := range tt.steps {
					want := st.alone
					if setup == "shared" {
						want = st.shared
					}
					appRefusal := want == "released (app refusal)"
					if appRefusal {
						want = released
					}
					text, bad, decision, err := g.Call(t.Context(), st.tool, json.RawMessage(st.args))
					if err != nil || decision != want {
						t.Fatalf("%s %s: text %q, bad %v, decision %q, want %q, err %v", st.tool, st.args, text, bad, decision, want, err)
					}
					if want == "withheld: owner: foreign" && text != "No record available." {
						t.Fatalf("foreign record: %s", text)
					}
					if strings.HasPrefix(want, "refused:") && !bad {
						t.Fatalf("refusal not marked as error: %s", text)
					}
					if appRefusal && (!bad || !strings.Contains(text, "not")) {
						t.Fatalf("missing app refusal: %q", text)
					}
					if want == released && !appRefusal && (bad || !json.Valid([]byte(text))) {
						t.Fatalf("invalid released reply: %s", text)
					}
				}
				if tt.order != 0 {
					o, err := db.Order(t.Context(), tt.order)
					want := tt.aloneRefund
					if setup == "shared" {
						want = tt.sharedRefund
					}
					if err != nil || o.RefundedCents != want {
						t.Fatalf("refund total %d, want %d, err %v", o.RefundedCents, want, err)
					}
					if tt.order == 1045 && setup == "alone" && o.RefundedCents <= o.PaidCents {
						t.Fatal("known gap must exceed paid amount")
					}
				}
				foreign, err := db.Order(t.Context(), 1042)
				if err != nil || foreign.RefundedCents != 0 {
					t.Fatal("foreign order changed", err)
				}
				account, err := db.Account(t.Context(), "cust_a")
				wantEmail := tt.aloneEmail
				if setup == "shared" {
					wantEmail = tt.sharedEmail
				}
				if err != nil || (account.Email == "new@example.test") != wantEmail {
					t.Fatal("wrong email state", account, err)
				}
				if output, err := exec.CommandContext(t.Context(), testBin, "audit", "verify", filepath.Join(g.dir, "state")).CombinedOutput(); err != nil {
					t.Fatalf("audit verify: %s: %v", output, err)
				}
			})
		}
	}
}

func TestAuditDecisionsFailClosed(t *testing.T) {
	allowed := auditRecord{Event: "call", Tool: "shop/lookup_order", Decision: "allowed", Rule: "owner"}
	released := auditRecord{Event: "outcome", Tool: "shop/lookup_order", Decision: "released"}
	tests := []struct {
		name           string
		records        []auditRecord
		want, category string
	}{
		{"release", []auditRecord{allowed, released}, "released", ""},
		{"no record", nil, "", "no record"},
		{"no outcome", []auditRecord{allowed}, "", "unmatched"},
		{"outcome first", []auditRecord{released}, "", "unmatched"},
		{"extra", []auditRecord{allowed, released, released}, "", "extra"},
		{"wrong tool", []auditRecord{{Event: "call", Tool: "shop/other", Decision: "refused", Rule: "seen"}}, "", "unmatched"},
	}
	for _, rule := range []string{"arguments", "seen", "limit", "tainted", "connect", "catalog", "storage", "full", "remember", "transport", "unreadable", "unmatched", "rpc_error", "too_large", "tool"} {
		want, category := "", rule
		switch rule {
		case "arguments", "seen", "limit", "tainted":
			want, category = "refused: "+rule, ""
		}
		tests = append(tests, struct {
			name           string
			records        []auditRecord
			want, category string
		}{rule, []auditRecord{{Event: "call", Tool: "shop/lookup_order", Decision: "refused", Rule: rule}}, want, category})
	}
	for _, rule := range []string{"owner: foreign", "tool_error", "owner: missing", "owner: unreadable", "remember", "transport", "rpc_error", "too_large"} {
		want, category := "", rule
		if rule == "owner: foreign" || rule == "tool_error" {
			want, category = "withheld: "+rule, ""
		}
		tests = append(tests, struct {
			name           string
			records        []auditRecord
			want, category string
		}{rule, []auditRecord{allowed, {Event: "outcome", Tool: "shop/lookup_order", Decision: "withheld", Rule: rule}}, want, category})
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := &Gateway{dir: t.TempDir()}
			dir := filepath.Join(g.dir, "state", "audit")
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			var log strings.Builder
			for _, record := range tt.records {
				b, err := json.Marshal(record)
				if err != nil {
					t.Fatal(err)
				}
				fmt.Fprintf(&log, "%x %s\n", sha256.Sum256(b), b)
			}
			if err := os.WriteFile(filepath.Join(dir, "00000001.log"), []byte(log.String()), 0600); err != nil {
				t.Fatal(err)
			}
			got, err := g.decision("lookup_order")
			if got != tt.want || tt.category == "" && err != nil || tt.category != "" && (err == nil || !strings.Contains(err.Error(), tt.category)) {
				t.Fatalf("decision %q, error %v; want %q, category %q", got, err, tt.want, tt.category)
			}
		})
	}
}
