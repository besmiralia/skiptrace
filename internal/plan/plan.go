package plan

import (
	"errors"
	"runtime"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/envkey"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/record"
	"github.com/besmiralia/skiptrace/internal/store"
)

type Decision string

const (
	DecisionRun  Decision = "run"
	DecisionSkip Decision = "skip"
)

type Item struct {
	Command  model.Command
	Decision Decision
	Reason   string
	Record   *model.Record
	Mismatch *model.Mismatch
	Key      string
}

func Plan(cmd model.Command, st *store.Local, repoRoot string, hmacKey []byte, cfg *config.Config, toolchainFP string) (*Item, error) {
	env := envkey.BuildEnvMap(hmacKey, &cfg.Env)
	km := model.KeyMaterial{
		Schema:      model.Schema,
		Name:        cmd.Name,
		Argv:        cmd.Argv,
		Cwd:         cmd.Cwd,
		Env:         env,
		ObserverSem: model.ObserverSem,
		Platform:    runtime.GOOS + "/" + runtime.GOARCH,
	}
	key, err := model.CommandKey(km)
	if err != nil {
		return nil, err
	}
	item := &Item{Command: cmd, Decision: DecisionRun, Reason: "no_record", Key: key}
	applyAlways(cmd, cfg, item)
	if item.Reason == "always_skip" {
		item.Decision = DecisionSkip
		return item, nil
	}
	if cmd.ForceRun && item.Reason != "always_run" {
		item.Decision = DecisionRun
		item.Reason = "always_run"
		return item, nil
	}
	if item.Reason == "always_run" {
		return item, nil
	}

	recs, err := st.List(key)
	if err != nil {
		var corrupt store.ErrCorruptRecords
		if errors.As(err, &corrupt) {
			item.Reason = "store_corrupt"
			return item, nil
		}
		return nil, err
	}
	window := cfg.Flaky.Window
	if window == 0 {
		window = model.FlakyWindow
	}
	if anyFailedInWindow(recs, window) {
		item.Reason = "flaky"
		return item, nil
	}

	for _, r := range recs {
		if r.Schema != model.Schema || !r.Observer.Complete || r.Result.Status != "pass" || r.Result.Flaky {
			continue
		}
		if r.Observer.Semantics != model.ObserverSem {
			continue
		}
		if !toolchainMatches(r, toolchainFP) {
			continue
		}
		m, err := record.FirstMismatch(repoRoot, cfg, r.Inputs)
		if err != nil {
			item.Reason = "inputs_error"
			return item, err
		}
		if m == nil {
			item.Decision = DecisionSkip
			item.Reason = "matched"
			item.Record = r
			return item, nil
		}
		item.Reason = "inputs_changed"
		item.Mismatch = m
		item.Record = r
		return item, nil
	}
	return item, nil
}

func anyFailedInWindow(recs []*model.Record, window int) bool {
	n := 0
	for _, r := range recs {
		if n >= window {
			break
		}
		if r.Result.Status == "fail" {
			return true
		}
		n++
	}
	return false
}

func toolchainMatches(r *model.Record, current string) bool {
	if current == "" {
		return true
	}
	want := record.DigestToolchain(current)
	for _, in := range r.Inputs {
		if in.Path == "go-toolchain" {
			return in.Value == want
		}
	}
	return true
}

// NewestPassDurationMS returns duration_ms from the newest passing complete record, if any.
func NewestPassDurationMS(cmd model.Command, st *store.Local, repoRoot string, hmacKey []byte, cfg *config.Config, toolchainFP string) (int64, bool, error) {
	item, err := Plan(cmd, st, repoRoot, hmacKey, cfg, toolchainFP)
	if err != nil {
		return 0, false, err
	}
	recs, err := st.List(item.Key)
	if err != nil {
		return 0, false, err
	}
	for _, r := range recs {
		if r.Result.Status == "pass" && r.Observer.Complete {
			return r.Result.DurationMS, true, nil
		}
	}
	return 0, false, nil
}
