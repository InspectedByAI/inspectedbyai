package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"github.com/InspectedByAI/inspectedbyai/internal/quality"
)

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: quality-eval sample|build|label|judge")
	}
	f := flag.NewFlagSet(args[0], flag.ContinueOnError)
	switch args[0] {
	case "sample":
		base := f.String("base", "", "baseline dev run")
		head := f.String("head", "", "head dev run")
		seed := f.Int64("seed", 0, "shuffle seed")
		out := f.String("out", "", "output directory")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if *base == "" || *head == "" || *out == "" || f.NArg() != 0 {
			return fmt.Errorf("base, head and out required")
		}
		return quality.Sample(*base, *head, *seed, *out)
	case "build", "label":
		dir := f.String("dir", "", "evaluation directory")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if *dir == "" || f.NArg() != 0 {
			return fmt.Errorf("dir required")
		}
		if args[0] == "build" {
			return quality.Build(*dir)
		}
		return quality.LabelItems(*dir, os.Stdin, os.Stdout)
	case "judge":
		var o quality.JudgeOptions
		f.StringVar(&o.Dir, "dir", "", "items directory")
		f.StringVar(&o.Model, "model", "", "judge model")
		f.StringVar(&o.Effort, "effort", "", "reasoning effort")
		f.StringVar(&o.Judge, "judge", "", "gpt, claude or grok (required)")
		f.StringVar(&o.Bin, "bin", "", "judge executable")
		f.IntVar(&o.Judgments, "judgments", 3, "judgments per item")
		f.IntVar(&o.Parallel, "parallel", 3, "concurrent processes")
		if err := f.Parse(args[1:]); err != nil {
			return err
		}
		if o.Dir == "" || f.NArg() != 0 {
			return fmt.Errorf("dir required")
		}
		return quality.Judge(ctx, o)
	default:
		return fmt.Errorf("unknown subcommand %q", args[0])
	}
}
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
