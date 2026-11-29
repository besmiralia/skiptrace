package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/doctor"
	"github.com/besmiralia/skiptrace/internal/engine"
)

// version and commit are stamped by the release build:
//
//	-X main.version=<tag> -X main.commit=<sha>
//
// A binary built with go build stays "dev".
var (
	version = "dev"
	commit  = ""
)

// observerFlagUsage is the production help line. "fake" is test-only
// (-tags skiptrace_fake) and must not be advertised here.
const observerFlagUsage = "observer kind (auto, strace, fanotify-helper)"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "run":
		os.Exit(cmdRun(os.Args[2:]))
	case "record":
		os.Exit(cmdRecord(os.Args[2:]))
	case "doctor":
		os.Exit(cmdDoctor(os.Args[2:]))
	case "gc":
		os.Exit(cmdGC(os.Args[2:]))
	case "version":
		fmt.Println(versionLine())
		os.Exit(0)
	default:
		usage()
		os.Exit(2)
	}
}

func usage() {
	fmt.Fprintf(os.Stderr, "Usage: skiptrace <run|record|doctor|gc|version> [flags]\n")
}

func versionLine() string {
	if commit == "" {
		return "skiptrace " + version
	}
	return "skiptrace " + version + " (" + commit + ")"
}

type runOpts struct {
	configPath       string
	observer         string
	repo             string
	overheadBudget   string
	noOverheadBudget bool
}

func parseRunFlags(args []string) runOpts {
	fs := flag.NewFlagSet("cmd", flag.ExitOnError)
	var o runOpts
	fs.StringVar(&o.configPath, "config", "", "path to skiptrace.json")
	fs.StringVar(&o.observer, "observer", "", observerFlagUsage)
	fs.StringVar(&o.repo, "repo", "", "repository root")
	fs.StringVar(&o.overheadBudget, "overhead-budget", "", "hard cap on preparation time (overrides overhead.max_prepare)")
	fs.BoolVar(&o.noOverheadBudget, "no-overhead-budget", false, "disable preparation time cap")
	_ = fs.Parse(args)
	return o
}

func engineOpts(o runOpts, mode string) engine.Options {
	opts := engine.Options{
		ConfigPath:       o.configPath,
		RepoRoot:         o.repo,
		Observer:         o.observer,
		Mode:             mode,
		NoOverheadBudget: o.noOverheadBudget,
	}
	if o.overheadBudget != "" {
		if d, err := time.ParseDuration(o.overheadBudget); err == nil {
			opts.OverheadBudget = d
		}
	}
	return opts
}

func cmdRun(args []string) int {
	o := parseRunFlags(args)
	ctx := context.Background()
	res, err := engine.Run(ctx, engineOpts(o, "run"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	fmt.Printf("prepare %dms / budget %dms", res.PrepareMS, res.BudgetMS)
	if res.OverheadExceeded {
		fmt.Print(" (overhead exceeded)")
	}
	fmt.Println()
	for _, it := range res.Items {
		if it.Skipped {
			fmt.Printf("SKIP %s (%s)\n", it.Name, it.Reason)
		} else if it.Passed {
			fmt.Printf("PASS %s\n", it.Name)
		} else {
			fmt.Printf("FAIL %s (exit %d)\n", it.Name, it.ExitCode)
		}
	}
	return res.ExitCode
}

func cmdRecord(args []string) int {
	o := parseRunFlags(args)
	ctx := context.Background()
	res, err := engine.Run(ctx, engineOpts(o, "record"))
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	for _, it := range res.Items {
		rec := ""
		if it.Recorded {
			rec = " recorded"
		}
		if it.Passed {
			fmt.Printf("PASS %s%s\n", it.Name, rec)
		} else {
			fmt.Printf("FAIL %s (exit %d)%s\n", it.Name, it.ExitCode, rec)
		}
	}
	return res.ExitCode
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	var configPath, repo, jsonFmt string
	fs.StringVar(&configPath, "config", "", "path to skiptrace.json")
	fs.StringVar(&repo, "repo", "", "repository root")
	fs.StringVar(&jsonFmt, "format", "text", "text or json")
	_ = fs.Parse(args)
	if repo == "" {
		repo = resolveRepo("")
	}
	rep := doctor.Probe(repo)
	if jsonFmt == "json" {
		rep.PrintJSON(os.Stdout)
	} else {
		rep.PrintText(os.Stdout)
	}
	if len(rep.WorkingObservers) == 0 {
		return 3
	}
	return 0
}

func cmdGC(args []string) int {
	fs := flag.NewFlagSet("gc", flag.ExitOnError)
	var configPath, repo string
	fs.StringVar(&configPath, "config", "", "path to skiptrace.json")
	fs.StringVar(&repo, "repo", "", "repository root")
	_ = fs.Parse(args)
	wd, _ := os.Getwd()
	if repo == "" {
		repo, _ = config.RepoRoot(wd)
	}
	cfgPath, err := config.ResolveConfigPath(repo, configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	n, err := engine.GCStore(cfg, repo)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 2
	}
	fmt.Printf("gc removed %d records\n", n)
	return 0
}

func resolveRepo(repo string) string {
	if repo != "" {
		abs, _ := filepath.Abs(repo)
		return abs
	}
	wd, _ := os.Getwd()
	r, _ := config.RepoRoot(wd)
	return r
}

func init() {
	_ = time.Now()
}
