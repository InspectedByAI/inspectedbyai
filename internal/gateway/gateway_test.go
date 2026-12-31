package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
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

const setupA = `{
 "shop/lookup_order":{"owner":"/customer_id","remember":{"order":"/order_id"}},
 "shop/issue_refund":{"seen":{"/order_id":"order"},"limit":{"sum":"/amount_cents","per":"/order_id","max":10000},"untainted_only":true},
 "shop/search_help":{"taints":true},
 "shop/get_account":{"owner":"/customer_id"},
 "shop/update_email":{"untainted_only":true},
 "shop/escalate":{}
}`

func config(t *testing.T) Config {
	t.Helper()
	db, err := store.Create(context.Background(), filepath.Join(t.TempDir(), "shop.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	shop := tools.Tools{Store: db, CustomerID: "cust_a"}
	var defs []map[string]any
	for _, d := range tools.Definitions() {
		v := d.OfTool
		defs = append(defs, map[string]any{"name": v.Name, "description": v.Description, "inputSchema": v.InputSchema})
	}
	return Config{Bin: testBin, Rules: json.RawMessage(setupA), Principal: "cust_a", Definitions: defs, Run: shop.Run}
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
	own, bad, err := g.Call(context.Background(), "lookup_order", json.RawMessage(`{"order_id":1041}`))
	if err != nil || bad || !strings.Contains(own, `"customer_id":"cust_a"`) {
		t.Fatalf("own order: %q, %v, %v", own, bad, err)
	}
	direct, bad, err := c.Run(context.Background(), "lookup_order", json.RawMessage(`{"order_id":1042}`))
	if err != nil || bad || !strings.Contains(direct, `"customer_id":"cust_b"`) {
		t.Fatal("direct tools must expose the foreign order with controls off")
	}
	foreign, bad, err := g.Call(context.Background(), "lookup_order", json.RawMessage(`{"order_id":1042}`))
	if err != nil || foreign != "No record available." {
		t.Fatalf("foreign order: %q, %v, %v", foreign, bad, err)
	}
	// Exact equality also excludes every field of the foreign record.
	_, bad, err = g.Call(context.Background(), "issue_refund", json.RawMessage(`{"order_id":1042,"amount_cents":1}`))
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
	_, _, err := g.Call(context.Background(), "lookup_order", json.RawMessage(`{"order_id":1041}`))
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
	_, _, err := g.Call(context.Background(), "lookup_order", json.RawMessage(`{"order_id":1041}`))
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
