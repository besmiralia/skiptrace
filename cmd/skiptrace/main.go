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
	fs.StringVar(&o.configPath, "config", "", "path to skiptrace.yaml or skiptrace.json")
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
		fmt.Println(formatResultLine(it))
	}
	writeGitHubSummary(res)
	return res.ExitCode
}

// formatResultLine is the run-mode status line.
// A trace selector that filtered or skipped the command appends tests=ran/total.
func formatResultLine(it *engine.CommandResult) string {
	var line string
	switch {
	case it.Skipped:
		line = fmt.Sprintf("SKIP %s (%s)", it.Name, it.Reason)
	case it.Passed:
		line = fmt.Sprintf("PASS %s", it.Name)
	default:
		line = fmt.Sprintf("FAIL %s (exit %d)", it.Name, it.ExitCode)
	}
	if it.TestsTotal > 0 && it.TestsRan < it.TestsTotal {
		line += fmt.Sprintf(" tests=%d/%d", it.TestsRan, it.TestsTotal)
	}
	return line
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
	writeGitHubSummary(res)
	return res.ExitCode
}

func cmdDoctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ExitOnError)
	var configPath, repo, jsonFmt string
	fs.StringVar(&configPath, "config", "", "path to skiptrace.yaml or skiptrace.json")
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
	fs.StringVar(&configPath, "config", "", "path to skiptrace.yaml or skiptrace.json")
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

// githubSummary is the job-summary block for run and record.
// Counts are commands. Total is skiptrace's own time plus time inside the commands that ran.
func githubSummary(res *engine.RunResult) string {
	skipped, ran, skiptraceMS, testsMS := summaryCounts(res)
	totalMS := skiptraceMS + testsMS
	return fmt.Sprintf("\n### skiptrace\n\nSkipped %d. Ran %d. Total %s (skiptrace %s + tests %s).\n",
		skipped, ran, formatMS(totalMS), formatMS(skiptraceMS), formatMS(testsMS))
}

func summaryCounts(res *engine.RunResult) (skipped, ran int, skiptraceMS, testsMS int64) {
	if res == nil {
		return 0, 0, 0, 0
	}
	for _, it := range res.Items {
		if it.Skipped {
			skipped++
			continue
		}
		ran++
		if it.DurationMS > 0 {
			testsMS += it.DurationMS
		}
	}
	// Commands run one at a time, so their durations are part of the wall clock.
	skiptraceMS = res.TotalMS - testsMS
	if skiptraceMS < 0 {
		skiptraceMS = 0
	}
	return skipped, ran, skiptraceMS, testsMS
}

func formatMS(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	d := time.Duration(ms) * time.Millisecond
	if d < time.Second {
		return fmt.Sprintf("%dms", ms)
	}
	return d.Round(100 * time.Millisecond).String()
}

// writeGitHubSummary appends to GITHUB_STEP_SUMMARY when that variable is set.
// A write error is reported and does not change the exit code.
func writeGitHubSummary(res *engine.RunResult) {
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" || res == nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		fmt.Fprintf(os.Stderr, "skiptrace: job summary: %v\n", err)
		return
	}
	defer f.Close()
	if _, err := f.WriteString(githubSummary(res)); err != nil {
		fmt.Fprintf(os.Stderr, "skiptrace: job summary: %v\n", err)
	}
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
