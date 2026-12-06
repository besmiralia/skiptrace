package engine

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/envkey"
	"github.com/besmiralia/skiptrace/internal/expand"
	"github.com/besmiralia/skiptrace/internal/observe"
	"github.com/besmiralia/skiptrace/internal/overhead"
	"github.com/besmiralia/skiptrace/internal/plan"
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
	// ExecutedArgv is the argv passed to the observer. It is nil when the command was not started.
	ExecutedArgv []string
	// TestsRan and TestsTotal are set when a trace selector filtered the command or skipped it.
	// TestsTotal is the number of stored tests. TestsRan is how many of those ran, 0 when the command was skipped.
	// Both stay 0 when no selector filtered or skipped the command.
	TestsRan   int
	TestsTotal int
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
	// Factory overrides language expansion. Nil uses the built-in strategies.
	Factory *expand.Factory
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
	if cfgPath == "" {
		name, err := config.ResolveDefaultTestsFile(repoRoot)
		if err != nil {
			return nil, err
		}
		cfg.Tests = name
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
	fac := opts.Factory
	if fac == nil {
		fac = expand.BuiltinFactory()
	}
	commands, err = fac.Commands(ctx, cfg, repoRoot, commands)
	if err != nil {
		return nil, err
	}
	works, err := attachSelectors(ctx, fac, cfg, repoRoot, commands)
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
	for _, w := range works {
		if d, ok, _ := plan.NewestPassDurationMS(w.cmd, st, repoRoot, hmacKey, cfg, toolchain); ok {
			tFull += d
			known++
		}
	}
	budgetLimit := oh.ComputeLimit(len(works), tFull, known)

	plans := make([]*plan.Item, 0, len(works))
	overheadExceeded := overhead.OverBudget(clock, budgetLimit, oh.Disabled)

	for _, w := range works {
		cmd := w.cmd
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

	needRun := commandNeedsRun(opts, plans, false)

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
	if needRun && overhead.OverBudget(clock, budgetLimit, oh.Disabled) && oh.OnExceed == "run-all" {
		overheadExceeded = true
		revokeSkips(plans, "overhead_budget")
		needRun = true
	}

	// A trace selector can turn a matched skip into a subset run, or leave the
	// command skipped. Do that after the reasons that force every command to run.
	preps, err := prepareTraces(ctx, fac, opts, cfg, repoRoot, works, plans)
	if err != nil {
		_ = candidate.Close()
		return nil, err
	}
	needRun = commandNeedsRun(opts, plans, opts.Mode == "run" && !observerReady)

	var obs observe.Observer
	if needRun {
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
	items, allOK, err := execEnv{
		ctx: ctx, opts: opts, repoRoot: repoRoot, cfg: cfg, st: st,
		hmac: hmacKey, toolchain: toolchain, obs: obs, fac: fac,
	}.runWorks(works, plans, preps)
	if err != nil {
		return nil, err
	}
	rr.Items = items

	rr.AllPassed = allOK
	if allOK {
		rr.ExitCode = 0
	} else {
		rr.ExitCode = 1
	}
	rr.TotalMS = clock.Elapsed().Milliseconds()
	return rr, nil
}

func commandNeedsRun(opts Options, plans []*plan.Item, force bool) bool {
	if opts.Mode == "record" || force {
		return true
	}
	for _, item := range plans {
		if item.Reason == "always_skip" {
			continue
		}
		if item.Decision != plan.DecisionSkip {
			return true
		}
	}
	return false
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
