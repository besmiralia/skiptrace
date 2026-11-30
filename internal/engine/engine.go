package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/envkey"
	"github.com/besmiralia/skiptrace/internal/golang"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/observe"
	"github.com/besmiralia/skiptrace/internal/overhead"
	"github.com/besmiralia/skiptrace/internal/plan"
	"github.com/besmiralia/skiptrace/internal/record"
	"github.com/besmiralia/skiptrace/internal/store"
)

type RunResult struct {
	Items            []*CommandResult
	ExitCode         int
	Observer         string
	AllPassed        bool
	PrepareMS        int64
	BudgetMS         int64
	OverheadExceeded bool
	// TotalMS is wall-clock time from the start of Run until it returns.
	// Command durations are included. Preparation and record writes are too.
	TotalMS int64
}

type CommandResult struct {
	Name     string
	Decision plan.Decision
	Reason   string
	Skipped  bool
	Passed   bool
	Recorded bool
	ExitCode int
	// DurationMS is how long the command process ran. It stays 0 when the command was skipped.
	DurationMS int64
}

type Options struct {
	ConfigPath       string
	RepoRoot         string
	Observer         string
	Mode             string
	ReadOnly         bool
	OverheadBudget   time.Duration
	NoOverheadBudget bool
	PrepareSleep     time.Duration
}

func GoToolchainVersion() string {
	out, err := exec.Command("go", "version").CombinedOutput()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func revokeSkips(plans []*plan.Item, reason string) {
	for _, item := range plans {
		if item.Decision == plan.DecisionSkip {
			item.Decision = plan.DecisionRun
			item.Reason = reason
		}
	}
}

func Run(ctx context.Context, opts Options) (*RunResult, error) {
	clock := overhead.NewClock()
	repoRoot := opts.RepoRoot
	if repoRoot == "" {
		wd, _ := os.Getwd()
		r, err := config.RepoRoot(wd)
		if err != nil {
			return nil, err
		}
		repoRoot = r
	}
	cfgPath, err := config.ResolveConfigPath(repoRoot, opts.ConfigPath)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, err
	}
	if opts.PrepareSleep == 0 {
		if v := os.Getenv("SKIPTRACE_TEST_PREPARE_SLEEP"); v != "" {
			if d, e := time.ParseDuration(v); e == nil {
				opts.PrepareSleep = d
			}
		}
	}
	commands, err := config.LoadTests(cfg.Tests, repoRoot)
	if err != nil {
		return nil, err
	}
	commands, err = expandGoCommands(ctx, cfg, repoRoot, commands)
	if err != nil {
		return nil, err
	}
	storePath := config.ResolveStorePath(cfg, repoRoot)
	st, err := store.OpenLocal(storePath)
	if err != nil {
		return nil, err
	}
	hmacKey, err := st.HMACKey()
	if err != nil {
		return nil, err
	}
	toolchain := GoToolchainVersion()

	oh := overhead.SettingsFromConfig(cfg, opts.OverheadBudget, opts.NoOverheadBudget)
	var tFull int64
	known := 0
	for _, cmd := range commands {
		if d, ok, _ := plan.NewestPassDurationMS(cmd, st, repoRoot, hmacKey, cfg, toolchain); ok {
			tFull += d
			known++
		}
	}
	budgetLimit := oh.ComputeLimit(len(commands), tFull, known)

	plans := make([]*plan.Item, 0, len(commands))
	overheadExceeded := overhead.OverBudget(clock, budgetLimit, oh.Disabled)

	for _, cmd := range commands {
		item, err := plan.Plan(cmd, st, repoRoot, hmacKey, cfg, toolchain)
		// always_skip handled in Plan
		if err != nil {
			return nil, err
		}
		if opts.Mode == "record" {
			item.Decision = plan.DecisionRun
		} else if overheadExceeded && oh.OnExceed == "run-all" {
			revokeSkips(plans, "overhead_budget")
			if item.Decision == plan.DecisionSkip {
				item.Decision = plan.DecisionRun
				item.Reason = "overhead_budget"
			}
		}
		plans = append(plans, item)
		if opts.PrepareSleep > 0 {
			time.Sleep(opts.PrepareSleep)
		}
		if overhead.OverBudget(clock, budgetLimit, oh.Disabled) {
			overheadExceeded = true
			if oh.OnExceed == "run-all" {
				revokeSkips(plans, "overhead_budget")
			}
		}
	}

	needRun := opts.Mode == "record"
	for _, item := range plans {
		if item.Reason == "always_skip" {
			continue
		}
		if item.Decision != plan.DecisionSkip {
			needRun = true
			break
		}
	}

	obsKind := opts.Observer
	if obsKind == "" {
		obsKind = cfg.Observer.Kind
	}
	candidate, err := observe.Select(obsKind, cfg.Observer.HelperPath, cfg.Observer.StracePath, repoRoot)
	if err != nil {
		return nil, err
	}
	observerReady := candidate.Probe(repoRoot) == nil
	if opts.Mode == "run" && !observerReady {
		revokeSkips(plans, "observer_incomplete")
		needRun = true
	}

	var obs observe.Observer
	if needRun {
		if overhead.OverBudget(clock, budgetLimit, oh.Disabled) {
			overheadExceeded = true
			if oh.OnExceed == "run-all" {
				revokeSkips(plans, "overhead_budget")
				needRun = true
			}
		}
		obs = candidate
		defer obs.Close()
	} else {
		_ = candidate.Close()
	}

	parallel := cfg.Jobs > 1 && observe.CgroupAttributionAvailable()
	if !parallel {
		cfg.Jobs = 1
	}

	rr := &RunResult{
		PrepareMS:        clock.Elapsed().Milliseconds(),
		BudgetMS:         budgetLimit.Milliseconds(),
		OverheadExceeded: overheadExceeded,
	}
	if obs != nil {
		rr.Observer = obs.Name()
	}
	allOK := true

	for idx, cmd := range commands {
		item := plans[idx]
		cr := &CommandResult{Name: cmd.Name, Decision: item.Decision, Reason: item.Reason}
		if item.Reason == "always_skip" {
			cr.Skipped = true
			cr.Passed = true
			rr.Items = append(rr.Items, cr)
			continue
		}
		if item.Decision == plan.DecisionSkip && opts.Mode != "record" {
			cr.Skipped = true
			cr.Passed = true
			rr.Items = append(rr.Items, cr)
			continue
		}
		if obs == nil {
			cr.Passed = false
			cr.ExitCode = 1
			if cr.Reason == "" {
				cr.Reason = "observer_unavailable"
			}
			allOK = false
			rr.Items = append(rr.Items, cr)
			continue
		}

		cwd := filepath.Join(repoRoot, filepath.FromSlash(cmd.Cwd))
		childEnv := os.Environ()
		start := time.Now()
		events, exitCode, stdout, stderr, complete, incomplete, runErr := obs.Run(ctx, cmd.Argv, cwd, childEnv, repoRoot)
		elapsed := time.Since(start)
		cr.DurationMS = elapsed.Milliseconds()
		if runErr != nil {
			cr.Passed = false
			cr.ExitCode = 1
			allOK = false
			rr.Items = append(rr.Items, cr)
			continue
		}
		cr.ExitCode = exitCode
		cr.Passed = exitCode == 0
		if !cr.Passed {
			allOK = false
		}

		writeRecord := opts.Mode == "record" || (!opts.ReadOnly && complete && (cr.Passed || exitCode != 0))
		if writeRecord {
			b := record.NewBuilder(repoRoot, cfg)
			b.Observer = obs.Name()
			b.Kernel = kernelRelease()
			b.AddEvents(events...)
			if !complete {
				b.Complete = false
				for _, r := range incomplete {
					b.MarkIncomplete(r)
				}
			}
			envMap := envkey.BuildEnvMap(hmacKey, &cfg.Env)
			rec, err := b.Build(cmd, envMap, exitCode, elapsed, stdout, stderr, toolchain)
			if err != nil {
				return nil, err
			}
			if rec.Observer.Complete && (rec.Result.Status == "pass" || rec.Result.Status == "fail") {
				if err := st.WriteRecord(rec); err == nil {
					cr.Recorded = true
				}
			}
		}
		rr.Items = append(rr.Items, cr)
	}

	rr.AllPassed = allOK
	if allOK {
		rr.ExitCode = 0
	} else {
		rr.ExitCode = 1
	}
	rr.TotalMS = clock.Elapsed().Milliseconds()
	return rr, nil
}

// expandGoCommands splits a go test command that selects more than one
// package into one command per package. A parent that matches always_skip
// stays one command so it is not executed. A parent that matches always_run
// marks each expanded package to run.
func expandGoCommands(ctx context.Context, cfg *config.Config, repoRoot string, commands []model.Command) ([]model.Command, error) {
	out := make([]model.Command, 0, len(commands))
	for _, cmd := range commands {
		run, skip := plan.Always(cmd, cfg)
		if skip && !run {
			out = append(out, cmd)
			continue
		}
		parts, err := golang.Expand(ctx, repoRoot, cmd)
		if err != nil {
			return nil, err
		}
		if run {
			for i := range parts {
				if parts[i].Name != cmd.Name {
					parts[i].ForceRun = true
				}
			}
		}
		out = append(out, parts...)
	}
	return out, nil
}

func kernelRelease() string {
	var uname unixUname
	if err := unameSyscall(&uname); err != nil {
		return runtime.GOOS
	}
	return strings.TrimSpace(byteToString(uname.Release[:]))
}

type unixUname struct {
	Sysname, Nodename, Release, Version, Machine [65]byte
}

func unameSyscall(u *unixUname) error {
	return unameLinux(u)
}

func byteToString(b []byte) string {
	n := 0
	for n < len(b) && b[n] != 0 {
		n++
	}
	return string(b[:n])
}

func unameLinux(u *unixUname) error {
	return unamePlatform(u)
}

func ExplainEnvHMAC(st *store.Local, name, value string) (string, error) {
	key, err := st.HMACKey()
	if err != nil {
		return "", err
	}
	m := envkey.BuildEnvMap(key, &config.EnvCfg{Redact: []string{"*SECRET*"}})
	return m[name], nil
}

func GCStore(cfg *config.Config, repoRoot string) (int, error) {
	st, err := store.OpenLocal(config.ResolveStorePath(cfg, repoRoot))
	if err != nil {
		return 0, err
	}
	maxAge, _ := time.ParseDuration(cfg.GC.MaxAge)
	if maxAge == 0 {
		maxAge = 720 * time.Hour
	}
	return st.GC(store.GCOptions{
		KeepPerCommand: cfg.GC.KeepPerCommand,
		KeepInputSets:  cfg.GC.KeepInputSets,
		MaxAge:         maxAge,
	})
}

var ErrDoctorNoObserver = fmt.Errorf("no observer available")
