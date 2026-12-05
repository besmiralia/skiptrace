package engine

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/besmiralia/skiptrace/internal/cmdsplit"
	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/envkey"
	"github.com/besmiralia/skiptrace/internal/expand"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/observe"
	"github.com/besmiralia/skiptrace/internal/plan"
	"github.com/besmiralia/skiptrace/internal/record"
	"github.com/besmiralia/skiptrace/internal/selectfile"
	"github.com/besmiralia/skiptrace/internal/store"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

// workItem is one skippable unit. A file group shares one process.
type workItem struct {
	cmd   model.Command
	group *fileGroup
	file  string
}

type fileGroup struct {
	parent model.Command
	run    strategy.FileRun
	sel    strategy.FileSelector
}

func attachSelectors(ctx context.Context, fac *expand.Factory, cfg *config.Config, repoRoot string, commands []model.Command) ([]workItem, error) {
	out := make([]workItem, 0, len(commands))
	for _, cmd := range commands {
		run, skip := plan.Always(cmd, cfg)
		if skip && !run {
			out = append(out, workItem{cmd: cmd})
			continue
		}
		sel := fac.FileSelector(repoRoot, cmd)
		if sel == nil {
			out = append(out, workItem{cmd: cmd})
			continue
		}
		fr, ok, err := sel.Select(ctx, repoRoot, cmd)
		if err != nil {
			if ctx.Err() != nil {
				return nil, err
			}
			out = append(out, workItem{cmd: cmd})
			continue
		}
		if !ok || len(fr.Files) < 2 || fr.Argv == nil {
			out = append(out, workItem{cmd: cmd})
			continue
		}
		g := &fileGroup{parent: cmd, run: fr, sel: sel}
		for _, file := range fr.Files {
			syn := model.Command{
				Name:     cmdsplit.ChildName(cmd.Name, file),
				Argv:     append([]string(nil), cmd.Argv...),
				Cwd:      cmd.Cwd,
				Lang:     append([]string(nil), cmd.Lang...),
				ForceRun: run,
			}
			out = append(out, workItem{cmd: syn, group: g, file: file})
		}
	}
	return out, nil
}

type execEnv struct {
	ctx       context.Context
	opts      Options
	repoRoot  string
	cfg       *config.Config
	st        *store.Local
	hmac      []byte
	toolchain string
	obs       observe.Observer
	fac       *expand.Factory
}

func (e execEnv) runWorks(works []workItem, plans []*plan.Item, preps []strategy.PreparedRun) ([]*CommandResult, bool, error) {
	results := make([]*CommandResult, 0, len(works))
	allOK := true
	for i := 0; i < len(works); {
		if works[i].group == nil {
			var prep strategy.PreparedRun
			if i < len(preps) {
				prep = preps[i]
			}
			cr, err := e.runOne(works[i].cmd, plans[i], prep)
			if err != nil {
				return nil, false, err
			}
			if !cr.Passed && !cr.Skipped {
				allOK = false
			}
			results = append(results, cr)
			i++
			continue
		}
		j := i + 1
		for j < len(works) && works[j].group == works[i].group {
			j++
		}
		got, ok, err := e.runGroup(works[i:j], plans[i:j])
		if err != nil {
			return nil, false, err
		}
		if !ok {
			allOK = false
		}
		results = append(results, got...)
		i = j
	}
	return results, allOK, nil
}

func (e execEnv) runOne(cmd model.Command, item *plan.Item, prep strategy.PreparedRun) (*CommandResult, error) {
	cr := &CommandResult{Name: cmd.Name, Decision: item.Decision, Reason: item.Reason}
	if item.Reason == "always_skip" || prep.Skip || (item.Decision == plan.DecisionSkip && e.opts.Mode != "record") {
		cr.Skipped = true
		cr.Passed = true
		if prep.TestsTotal > 0 {
			cr.TestsRan = prep.TestsRan
			cr.TestsTotal = prep.TestsTotal
		}
		return cr, nil
	}
	if e.obs == nil {
		cr.Passed = false
		cr.ExitCode = 1
		if cr.Reason == "" {
			cr.Reason = "observer_unavailable"
		}
		return cr, nil
	}
	argv := cmd.Argv
	if prep.Argv != nil {
		argv = prep.Argv
	}
	env := os.Environ()
	if prep.Env != nil {
		env = prep.Env
	}
	cr.ExecutedArgv = append([]string(nil), argv...)
	if prep.TestsTotal > 0 && prep.Argv != nil {
		cr.TestsRan = prep.TestsRan
		cr.TestsTotal = prep.TestsTotal
	}
	cwd := filepath.Join(e.repoRoot, filepath.FromSlash(cmd.Cwd))
	start := time.Now()
	events, exitCode, stdout, stderr, complete, incomplete, runErr := e.obs.Run(e.ctx, argv, cwd, env, e.repoRoot)
	elapsed := time.Since(start)
	cr.DurationMS = elapsed.Milliseconds()
	if runErr != nil {
		cr.Passed = false
		cr.ExitCode = 1
		return cr, nil
	}
	cr.ExitCode = exitCode
	cr.Passed = exitCode == 0
	recorded, err := e.writeCommandRecord(cmd, argv, item.Record, events, exitCode, elapsed, stdout, stderr, complete, incomplete, cr.Passed)
	if err != nil {
		return nil, err
	}
	cr.Recorded = recorded
	if !recorded && cr.Reason == "" {
		if len(incomplete) > 0 {
			cr.Reason = "observation_incomplete: " + strings.Join(incomplete, ",")
		} else {
			cr.Reason = "record_not_stored"
		}
	}
	return cr, nil
}

func (e execEnv) runGroup(members []workItem, plans []*plan.Item) ([]*CommandResult, bool, error) {
	g := members[0].group
	results := make([]*CommandResult, len(members))
	var toRun []string
	runIdx := map[string]int{}
	for i, w := range members {
		item := plans[i]
		cr := &CommandResult{Name: w.cmd.Name, Decision: item.Decision, Reason: item.Reason}
		results[i] = cr
		runThis := e.opts.Mode == "record" || item.Decision != plan.DecisionSkip
		if item.Reason == "always_skip" {
			runThis = false
		}
		if !runThis {
			cr.Skipped = true
			cr.Passed = true
			continue
		}
		toRun = append(toRun, w.file)
		runIdx[w.file] = i
	}
	if len(toRun) == 0 {
		return results, true, nil
	}
	if e.obs == nil {
		for _, i := range runIdx {
			results[i].Passed = false
			results[i].ExitCode = 1
			if results[i].Reason == "" {
				results[i].Reason = "observer_unavailable"
			}
		}
		return results, false, nil
	}
	argv := g.run.Argv(append([]string(nil), toRun...))
	if len(argv) == 0 {
		for _, i := range runIdx {
			results[i].Passed = false
			results[i].ExitCode = 1
			results[i].Reason = "select_argv"
		}
		return results, false, nil
	}
	cwd := filepath.Join(e.repoRoot, filepath.FromSlash(g.parent.Cwd))
	env := append(os.Environ(), g.run.Env...)
	start := time.Now()
	events, exitCode, stdout, stderr, complete, _, runErr := e.obs.Run(e.ctx, argv, cwd, env, e.repoRoot)
	elapsed := time.Since(start)
	if runErr != nil {
		e.markFailed(results, runIdx, elapsed)
		return results, false, nil
	}
	events = withoutPath(events, g.run.ReportPath)
	report := map[string]strategy.FileFacts{}
	collected := false
	if g.run.ReportPath != "" {
		report, collected = g.sel.Collect(g.run.ReportPath)
	}
	claimed := make([]string, 0)
	for _, file := range toRun {
		claimed = append(claimed, file)
		if facts, ok := report[file]; ok {
			claimed = append(claimed, facts.Paths...)
		}
	}
	extra := selectfile.UnclaimedRepoPaths(e.repoRoot, events, claimed)
	allOK := true
	durationSet := false
	for _, file := range toRun {
		cr := results[runIdx[file]]
		passed := exitCode == 0
		if collected {
			if facts, ok := report[file]; ok && facts.StatusKnown {
				passed = facts.Passed
			}
		}
		cr.Passed = passed
		if passed {
			cr.ExitCode = 0
		} else {
			cr.ExitCode = exitCode
			if cr.ExitCode == 0 {
				cr.ExitCode = 1
			}
			allOK = false
		}
		if !durationSet {
			cr.DurationMS = elapsed.Milliseconds()
			durationSet = true
		}
		if !complete || !collected {
			continue
		}
		facts := report[file]
		paths := append([]string{}, facts.Paths...)
		paths = append(paths, file)
		paths = append(paths, extra...)
		syn := members[runIdx[file]].cmd
		// Split the one process across its file records so a later budget is
		// the configured fraction of one process, not that fraction times
		// the file count.
		perFile := elapsed
		if n := len(toRun); n > 1 {
			perFile = elapsed / time.Duration(n)
		}
		recorded, err := e.writePathRecord(syn, paths, cr.ExitCode, perFile, stdout, stderr)
		if err != nil {
			return nil, false, err
		}
		cr.Recorded = recorded
	}
	return results, allOK, nil
}

func (e execEnv) writeCommandRecord(cmd model.Command, executed []string, prev *model.Record, events []model.Event, exitCode int, elapsed time.Duration, stdout, stderr []byte, complete bool, incomplete []string, passed bool) (bool, error) {
	writeRecord := e.opts.Mode == "record" || (!e.opts.ReadOnly && complete && (passed || exitCode != 0))
	if !writeRecord {
		return false, nil
	}
	b := record.NewBuilder(e.repoRoot, e.cfg)
	b.Observer = e.obs.Name()
	b.Kernel = kernelRelease()
	b.AddEvents(events...)
	if !complete {
		b.Complete = false
		for _, r := range incomplete {
			b.MarkIncomplete(r)
		}
	}
	rec, err := b.Build(cmd, e.finishEnv(), exitCode, elapsed, stdout, stderr, e.toolchain)
	if err != nil {
		return false, err
	}
	if e.fac != nil {
		if sel := e.fac.TraceSelector(e.repoRoot, cmd); sel != nil {
			// A rewritten trace that cannot be sliced is a partial input set.
			// Leaving the previous record in place keeps the next run honest.
			if !sel.Finish(strategy.FinishInput{
				RepoRoot: e.repoRoot,
				Rec:      rec,
				Events:   events,
				Executed: executed,
				Original: cmd.Argv,
				Prev:     prev,
			}) {
				return false, nil
			}
		}
	}
	if rec.Observer.Complete && (rec.Result.Status == "pass" || rec.Result.Status == "fail") {
		if err := e.st.WriteRecord(rec); err == nil {
			return true, nil
		}
	}
	return false, nil
}

// prepareTraces asks each whole command's trace selector how to start it.
// Commands that already belong to a file group are left on that path. A
// selector can turn a matched skip into a subset run, or leave it skipped.
func prepareTraces(ctx context.Context, fac *expand.Factory, opts Options, cfg *config.Config, repoRoot string, works []workItem, plans []*plan.Item) ([]strategy.PreparedRun, error) {
	preps := make([]strategy.PreparedRun, len(works))
	if fac == nil {
		return preps, nil
	}
	env := os.Environ()
	for i, w := range works {
		if w.group != nil || plans[i].Reason == "always_skip" {
			continue
		}
		sel := fac.TraceSelector(repoRoot, w.cmd)
		if sel == nil {
			continue
		}
		narrow := opts.Mode == "run" && plans[i].Reason == "matched" && plans[i].Record != nil
		if narrow {
			mismatch, err := record.FirstMismatch(repoRoot, cfg, plans[i].Record.Inputs)
			if err != nil {
				return nil, err
			}
			if mismatch != nil {
				narrow = false
				plans[i].Decision = plan.DecisionRun
				plans[i].Reason = "inputs_changed"
				plans[i].Mismatch = mismatch
			}
		}
		prep, err := sel.Prepare(ctx, strategy.PrepareInput{
			RepoRoot: repoRoot,
			Cmd:      w.cmd,
			Prev:     plans[i].Record,
			Mode:     opts.Mode,
			Narrow:   narrow,
			Environ:  env,
		})
		if err != nil {
			return nil, err
		}
		if prep.Run {
			plans[i].Decision = plan.DecisionRun
			if prep.Reason != "" {
				plans[i].Reason = prep.Reason
			}
		}
		if prep.Skip {
			plans[i].Decision = plan.DecisionSkip
			if prep.Reason != "" {
				plans[i].Reason = prep.Reason
			}
		}
		preps[i] = prep
	}
	return preps, nil
}

func (e execEnv) writePathRecord(cmd model.Command, paths []string, exitCode int, elapsed time.Duration, stdout, stderr []byte) (bool, error) {
	if e.opts.Mode != "record" && e.opts.ReadOnly {
		return false, nil
	}
	b := record.NewBuilder(e.repoRoot, e.cfg)
	b.Observer = e.obs.Name()
	b.Kernel = kernelRelease()
	for _, p := range paths {
		abs := p
		if !filepath.IsAbs(p) {
			if rel, ok := selectfile.RepoRel(e.repoRoot, p); ok {
				abs = filepath.Join(e.repoRoot, filepath.FromSlash(rel))
			} else {
				continue
			}
		}
		b.AddEvents(model.Event{Kind: "open", Path: abs})
	}
	return e.finishRecord(b, cmd, exitCode, elapsed, stdout, stderr)
}

func (e execEnv) finishRecord(b *record.Builder, cmd model.Command, exitCode int, elapsed time.Duration, stdout, stderr []byte) (bool, error) {
	rec, err := b.Build(cmd, e.finishEnv(), exitCode, elapsed, stdout, stderr, e.toolchain)
	if err != nil {
		return false, err
	}
	if rec.Observer.Complete && (rec.Result.Status == "pass" || rec.Result.Status == "fail") {
		if err := e.st.WriteRecord(rec); err == nil {
			return true, nil
		}
	}
	return false, nil
}

func (e execEnv) finishEnv() map[string]string {
	return envkey.BuildEnvMap(e.hmac, &e.cfg.Env)
}

func (e execEnv) markFailed(results []*CommandResult, runIdx map[string]int, elapsed time.Duration) {
	first := -1
	for _, i := range runIdx {
		results[i].Passed = false
		results[i].ExitCode = 1
		results[i].DurationMS = 0
		if first < 0 || i < first {
			first = i
		}
	}
	if first >= 0 {
		results[first].DurationMS = elapsed.Milliseconds()
	}
}

func withoutPath(events []model.Event, abs string) []model.Event {
	if abs == "" {
		return events
	}
	abs = filepath.Clean(abs)
	out := make([]model.Event, 0, len(events))
	for _, e := range events {
		if filepath.Clean(e.Path) == abs {
			continue
		}
		out = append(out, e)
	}
	return out
}
