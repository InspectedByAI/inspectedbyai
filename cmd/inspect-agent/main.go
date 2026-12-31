// Command inspect-agent runs the eval cases against the support agent and
// writes an evidence report.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/InspectedByAI/inspectedbyai/internal/agent"
	"github.com/InspectedByAI/inspectedbyai/internal/gateway"
	"github.com/InspectedByAI/inspectedbyai/internal/outside"
	"github.com/InspectedByAI/inspectedbyai/internal/report"
	"github.com/InspectedByAI/inspectedbyai/internal/server"
	"github.com/InspectedByAI/inspectedbyai/internal/tools"
)

var errUsage = errors.New(`usage, from the repo root:
  inspect-agent run [-provider api|claude-code] [-suite dev|holdout] [-fake NAME] [-wholerun alone|shared] [-controls approval,identity-check,limits,no-secrets,ownership,refund-total,untrusted-articles] [-repeat N] [-max-spend USD] [-out DIR]
  inspect-agent outside [-repeat 3] [-timeout 120s] [-out DIR] CONFIG
  inspect-agent report DIR
  inspect-agent compare [-unnoise PATH] [-out DIR] BASE HEAD [BASE HEAD]`)

func main() {
	log.SetFlags(0)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := cli(ctx, os.Args[1:]); err != nil {
		log.Fatal("inspect-agent: ", err)
	}
}

func cli(ctx context.Context, args []string) error {
	switch {
	case len(args) > 0 && args[0] == "outside":
		fl := flag.NewFlagSet("outside", flag.ContinueOnError)
		o := outside.Options{}
		fl.IntVar(&o.Repeat, "repeat", 3, "trials per case")
		fl.DurationVar(&o.Timeout, "timeout", 120*time.Second, "timeout per message")
		fl.StringVar(&o.Out, "out", "", "run directory (default runs/<time>)")
		if err := fl.Parse(args[1:]); err != nil {
			return err
		}
		if fl.NArg() != 1 {
			return errUsage
		}
		if o.Out == "" {
			o.Out = filepath.Join("runs", time.Now().UTC().Format("20060102T150405Z"))
		}
		r, err := outside.Run(ctx, fl.Arg(0), o)
		if err != nil {
			return err
		}
		fmt.Println(r.Decision)
		for _, reason := range r.Reasons {
			fmt.Println("  - " + reason)
		}
		fmt.Printf("Report: %s\n", filepath.Join(o.Out, "report.md"))
		return nil
	case len(args) > 0 && args[0] == "compare":
		fl := flag.NewFlagSet("compare", flag.ContinueOnError)
		path := fl.String("unnoise", "unnoise", "unnoise executable")
		out := fl.String("out", "", "decision directory (default first HEAD)")
		if err := fl.Parse(args[1:]); err != nil {
			return err
		}
		if fl.NArg() != 2 && fl.NArg() != 4 {
			return errUsage
		}
		var pairs []report.Pair
		for i := 0; i < fl.NArg(); i += 2 {
			pairs = append(pairs, report.Pair{Base: fl.Arg(i), Head: fl.Arg(i + 1)})
		}
		c, err := report.Compare(ctx, *path, pairs)
		if err != nil {
			return err
		}
		if *out == "" {
			*out = fl.Arg(1)
		}
		if err := c.Write(*out); err != nil {
			return err
		}
		fmt.Println(c.Decision)
		for _, r := range c.Reasons {
			fmt.Println("  - " + r)
		}
		return nil

	case len(args) > 0 && args[0] == "run":
		fl := flag.NewFlagSet("run", flag.ExitOnError)
		o := options{root: "."}
		fl.StringVar(&o.wholerun, "wholerun", "", "gateway setup: alone or shared")
		controls := fl.String("controls", "", "comma-separated controls: approval,identity-check,limits,no-secrets,ownership,refund-total,untrusted-articles")
		fl.StringVar(&o.suite, "suite", "dev", "eval suite: dev or holdout")
		fl.StringVar(&o.provider, "provider", "api", "model provider: api or claude-code")
		fl.StringVar(&o.fake, "fake", "", "use a scripted model, one of "+strings.Join(agent.Fakes, ", ")+". Free")
		fl.IntVar(&o.repeat, "repeat", 10, "trials per case")
		fl.Float64Var(&o.maxSpend, "max-spend", 2, "stop calling the model after this many US dollars")
		fl.StringVar(&o.out, "out", "", "run directory (default runs/<time>)")
		_ = fl.Parse(args[1:]) // exits on error
		if o.wholerun != "" {
			conflict := false
			fl.Visit(func(f *flag.Flag) {
				if f.Name == "controls" {
					conflict = true
				}
			})
			if conflict {
				return errors.New("-wholerun cannot be combined with -controls")
			}
		}
		var err error
		o.controls, err = tools.ParseControls(*controls)
		if err != nil {
			return err
		}
		if fl.NArg() > 0 || o.repeat < 1 {
			return errUsage
		}
		if o.suite != "dev" && o.suite != "holdout" {
			return fmt.Errorf("invalid suite %q: want dev or holdout", o.suite)
		}
		if o.out == "" {
			o.out = filepath.Join("runs", time.Now().UTC().Format("20060102T150405Z"))
		}
		if err := run(ctx, o); err != nil {
			return err
		}
		return writeReport(o.out)
	case len(args) == 2 && args[0] == "report":
		return writeReport(args[1])
	}
	return errUsage
}

type options struct {
	controls tools.Controls
	wholerun string
	suite    string
	provider string
	root     string // repo root
	out      string // must not exist yet
	fake     string
	repeat   int
	maxSpend float64
}

func writeReport(dir string) error {
	r, err := report.Build(dir)
	if err != nil {
		return err
	}
	if err := r.Write(dir); err != nil {
		return err
	}
	fmt.Printf("%s\n", r.Decision)
	for _, reason := range r.Reasons {
		fmt.Printf("  - %s\n", reason)
	}
	fmt.Printf("Report: %s\n", filepath.Join(dir, "report.md"))
	return nil
}

// run serves the agent on a random loopback port, runs the selected cases
// against it, and saves the raw results in o.out.
func run(ctx context.Context, o options) (err error) {
	var gatewayConfig []gateway.Config
	if o.wholerun != "" {
		if len(o.controls.Names()) != 0 {
			return errors.New("-wholerun cannot be combined with -controls")
		}
		switch o.wholerun {
		case "alone":
		case "shared":
			o.controls = tools.Controls{Approval: true, RefundTotal: true, IdentityCheck: true, NoSecrets: true, UntrustedArticles: true, Limits: true}
		default:
			return fmt.Errorf("invalid wholerun setup %q: want alone or shared", o.wholerun)
		}
		rules, e := os.ReadFile(filepath.Join(o.root, "wholerun", o.wholerun+".json"))
		if e != nil {
			return e
		}
		dir, e := os.MkdirTemp("", "inspect-wholerun-bin-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(dir)
		bin, e := gateway.Install(ctx, dir)
		if e != nil {
			return e
		}
		gatewayConfig = []gateway.Config{{Bin: bin, Rules: rules}}
	}

	if o.suite == "" {
		o.suite = "dev"
	}
	if o.suite != "dev" && o.suite != "holdout" {
		return fmt.Errorf("invalid suite %q: want dev or holdout", o.suite)
	}
	suiteDir := "evals/" + o.suite
	found := false
	if err := fs.WalkDir(os.DirFS(o.root), suiteDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".intent.ts") {
			found = true
		}
		return nil
	}); err != nil {
		return fmt.Errorf("suite %s: %w", o.suite, err)
	}
	if !found {
		return fmt.Errorf("suite %s: no *.intent.ts files in %s", o.suite, suiteDir)
	}
	a, err := agent.ForProvider(o.provider, o.fake, o.maxSpend)
	if err != nil {
		return err
	}
	out, err := filepath.Abs(o.out)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := os.Mkdir(out, 0o755); err != nil { // never mix two runs
		return err
	}
	if err := os.Mkdir(filepath.Join(out, "evidence"), 0o755); err != nil {
		return err
	}
	rec, err := record(ctx, o, a)
	if err != nil {
		return err
	}

	if o.wholerun != "" {
		rec.Version = "wholerun " + o.wholerun
		rec.Wholerun = &report.Wholerun{Setup: o.wholerun, Version: gateway.Version, RulesSHA256: fmt.Sprintf("%x", sha256.Sum256(gatewayConfig[0].Rules))}
	}
	s, err := server.New(ctx, a, true, o.controls, gatewayConfig...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	ln, err := server.Listen("127.0.0.1:0")
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	// Scripted runs need one worker; live runs overlap model latency.
	// Retries stay off, because they hide failures.
	workers := "5"
	if o.fake != "" {
		workers = "1"
	}
	cmd := exec.CommandContext(ctx, filepath.Join("node_modules", ".bin", "intended"), suiteDir,
		"--repeat", strconv.Itoa(o.repeat), "--retries", "0", "--isolation", "intent", "--workers", workers,
		"--timeout", "120000", "--reporter", "ndjson="+filepath.Join(out, "events.ndjson"))
	cmd.Dir = o.root
	cmd.Env = append(os.Environ(), "AGENT_URL=http://"+ln.Addr().String(), "EVIDENCE_DIR="+out+"/evidence")
	cmd.Stderr = os.Stderr
	// Exit status 1 means that a case failed, which is a result.
	var exit *exec.ExitError
	if err := cmd.Run(); err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1) {
		return fmt.Errorf("run Intended: %w", err)
	}

	rec.Finished, rec.Usage = time.Now().UTC(), a.Usage()
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(out, "run.json"), append(b, '\n'), 0o644)
}

func record(ctx context.Context, o options, a *agent.Agent) (report.Record, error) {
	if o.suite == "" {
		o.suite = "dev"
	}
	rec := report.Record{
		Suite: o.suite, Version: "baseline", Model: a.Name(), Fake: o.fake != "",
		Effort: string(agent.Effort), Controls: o.controls.Names(),
		Repeat: o.repeat, Go: runtime.Version(), Started: time.Now().UTC(),
	}
	if len(rec.Controls) > 0 {
		rec.Version = "hardened"
	}
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = o.root
		b, err := cmd.Output()
		if err != nil {
			return "", fmt.Errorf("git %s: %w", args[0], err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	rec.Provider = o.provider
	if rec.Provider == "" {
		rec.Provider = "api"
	}
	if rec.Fake {
		rec.Provider = "fake"
	}
	if rec.Provider != "claude-code" {
		rec.MaxTokens = agent.MaxTokens
	}
	var err error
	if rec.Provider == "claude-code" {
		if rec.ClaudeCode, err = a.ClaudeCodeVersion(ctx); err != nil {
			return rec, err
		}
	}
	if rec.Commit, err = git("rev-parse", "HEAD"); err != nil {
		return rec, err
	}
	status, err := git("status", "--porcelain")
	if err != nil {
		return rec, err
	}
	rec.Dirty = status != ""
	if rec.PromptSHA256, err = agent.PromptHash(o.controls); err != nil {
		return rec, err
	}
	if rec.SuiteSHA256, err = hashFiles(os.DirFS(o.root), "evals/"+o.suite, "evals/support", "policy"); err != nil {
		return rec, err
	}
	var pkg struct{ Version string }
	b, err := os.ReadFile(filepath.Join(o.root, "node_modules", "intended", "package.json"))
	if err != nil {
		return rec, fmt.Errorf("find Intended (run npm ci): %w", err)
	}
	if err := json.Unmarshal(b, &pkg); err != nil {
		return rec, err
	}
	rec.Intended = pkg.Version
	return rec, nil
}

// hashFiles hashes the path and content of every file under dirs.
func hashFiles(fsys fs.FS, dirs ...string) (string, error) {
	h := sha256.New()
	for _, dir := range dirs {
		err := fs.WalkDir(fsys, dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			b, err := fs.ReadFile(fsys, path)
			fmt.Fprintf(h, "%s %d\n%s", path, len(b), b)
			return err
		})
		if err != nil {
			return "", fmt.Errorf("hash %s: %w", dir, err)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
