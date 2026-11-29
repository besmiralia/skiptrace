//go:build skiptrace_fake

package plan_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/envkey"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/observe"
	"github.com/besmiralia/skiptrace/internal/plan"
	"github.com/besmiralia/skiptrace/internal/record"
	"github.com/besmiralia/skiptrace/internal/store"
)

func TestFlakyNeverSkip(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenLocal(filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	key, _ := st.HMACKey()
	cfg := config.Default()
	cmd := model.Command{Name: "unit", Argv: []string{"true"}, Cwd: "."}

	env := envkey.BuildEnvMap(key, &cfg.Env)
	for i := 0; i < 3; i++ {
		b := record.NewBuilder(dir, cfg)
		b.Observer = "fake"
		b.AddEvents()
		rec, _ := b.Build(cmd, env, 0, time.Millisecond, nil, nil, "")
		rec.Result.Status = "pass"
		rec.Observer.Complete = true
		_ = st.WriteRecord(rec)
	}
	// Newest record is a failure within the flaky window.
	b := record.NewBuilder(dir, cfg)
	b.Observer = "fake"
	failRec, _ := b.Build(cmd, env, 1, time.Millisecond, nil, nil, "")
	failRec.Result.Status = "fail"
	failRec.Observer.Complete = true
	_ = st.WriteRecord(failRec)
	item, err := plan.Plan(cmd, st, dir, key, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if item.Decision != plan.DecisionRun || item.Reason != "flaky" {
		t.Fatalf("want flaky run, got %s %s", item.Decision, item.Reason)
	}
}

func TestCompleteFailBlocksLaterSkip(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenLocal(filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	key, _ := st.HMACKey()
	cfg := config.Default()
	env := envkey.BuildEnvMap(key, &cfg.Env)
	cmd := model.Command{Name: "unit", Argv: []string{"false"}, Cwd: "."}
	b := record.NewBuilder(dir, cfg)
	b.Observer = "fake"
	failRec, _ := b.Build(cmd, env, 1, time.Millisecond, nil, nil, "")
	failRec.Result.Status = "fail"
	failRec.Observer.Complete = true
	_ = st.WriteRecord(failRec)
	b2 := record.NewBuilder(dir, cfg)
	passRec, _ := b2.Build(cmd, env, 0, time.Millisecond, nil, nil, "")
	passRec.Observer.Complete = true
	_ = st.WriteRecord(passRec)
	item, err := plan.Plan(cmd, st, dir, key, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if item.Decision != plan.DecisionRun || item.Reason != "flaky" {
		t.Fatalf("want flaky run, got %s %s", item.Decision, item.Reason)
	}
}

func TestUnchangedInputsSkip(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "input.txt")
	_ = os.WriteFile(f, []byte("x"), 0644)
	st, _ := store.OpenLocal(filepath.Join(dir, "store"))
	key, _ := st.HMACKey()
	cfg := config.Default()
	cmd := model.Command{Name: "unit", Argv: []string{"cat", "input.txt"}, Cwd: "."}
	b := record.NewBuilder(dir, cfg)
	b.Observer = "fake"
	b.AddEvents(observe.WalkRepoOpen(dir, "input.txt"))
	env := envkey.BuildEnvMap(key, &cfg.Env)
	rec, err := b.Build(cmd, env, 0, time.Millisecond, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WriteRecord(rec); err != nil {
		t.Fatal(err)
	}
	item, err := plan.Plan(cmd, st, dir, key, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if item.Decision != plan.DecisionSkip {
		t.Fatalf("expected skip, got %s (%s)", item.Decision, item.Reason)
	}
}
