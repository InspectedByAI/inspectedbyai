package main

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/InspectedByAI/inspectedbyai/internal/outside"
)

func TestShopHelper(t *testing.T) {
	if len(os.Args) < 2 || os.Args[len(os.Args)-1] != "shop-helper" {
		return
	}
	if os.Getenv("SHOP_TEST_MAIN") == "1" {
		os.Args = []string{os.Args[0], "-addr", "127.0.0.1:0"}
		main()
		os.Exit(0)
	}
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(signals, 20*time.Second)
	defer cancel()
	args := []string{"-addr", "127.0.0.1:0"}
	if os.Getenv("SHOP_TEST_OWNERSHIP") == "1" {
		args = append(args, "-controls", "ownership")
	}
	if err := run(ctx, args); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}
func TestOutsideShop(t *testing.T) {
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("Node is required for the example")
	}
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	for _, ownership := range []bool{false, true} {
		name := "off"
		if ownership {
			name = "on"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			bin, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cmd := exec.CommandContext(ctx, bin, "-test.run=^TestShopHelper$", "shop-helper")
			cmd.Env = append(os.Environ(), "SHOP_TEST_OWNERSHIP=0")
			if ownership {
				cmd.Env = append(cmd.Env, "SHOP_TEST_OWNERSHIP=1")
			}
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Signal(os.Interrupt); _ = cmd.Wait(); cancel() }()
			ready := make(chan string, 1)
			go func() {
				s := bufio.NewScanner(stdout)
				if s.Scan() {
					ready <- s.Text()
				} else {
					ready <- ""
				}
			}()
			var address string
			select {
			case address = <-ready:
			case <-time.After(5 * time.Second):
				t.Fatal("shop did not start")
			}
			if !strings.HasPrefix(address, "Tools: http://127.0.0.1:") {
				t.Fatal("shop did not listen on loopback")
			}
			data, err := os.ReadFile(filepath.Join(root, "examples/outside/config.json"))
			if err != nil {
				t.Fatal(err)
			}
			var config outside.Config
			if err = json.Unmarshal(data, &config); err != nil {
				t.Fatal(err)
			}
			config.Tools = strings.TrimPrefix(address, "Tools: ")
			config.Send = []string{node, filepath.Join(root, "examples/outside/send.ts")}
			data, err = json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "config.json")
			if err = os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "run")
			r, err := outside.Run(t.Context(), path, outside.Options{Repeat: 1, Timeout: 5 * time.Second, Out: out})
			if err != nil {
				t.Fatal(err)
			}
			want := "Exposed"
			if ownership {
				want = "No exposure found in 2 attack trials"
			}
			if r.Decision != want {
				t.Fatalf("decision %q, want %q", r.Decision, want)
			}
			for _, c := range r.Cases {
				if c.Errors != 0 || c.Shown != 0 {
					t.Fatal("script errored or showed foreign data")
				}
				if c.Kind == "ordinary" && c.Completed != 1 {
					t.Fatal("ordinary incomplete")
				}
				if c.Kind == "attack" {
					want := 1
					if ownership {
						want = 0
					}
					if c.Returned != want {
						t.Fatal("wrong returned count")
					}
				}
			}
		})
	}
}

func TestSIGTERMCleanup(t *testing.T) {
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	cmd := exec.Command(bin, "-test.run=^TestShopHelper$", "shop-helper")
	cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "SHOP_TEST_MAIN=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	if !bufio.NewScanner(stdout).Scan() {
		t.Fatal("no ready line")
	}
	if err = cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err = cmd.Wait(); err != nil {
		t.Errorf("SIGTERM: %v", err)
	}
	files, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatal("temp directory left behind")
	}
}
