//go:build skiptrace_fake

package overhead_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/engine"
	"github.com/besmiralia/skiptrace/internal/envkey"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/overhead"
	"github.com/besmiralia/skiptrace/internal/record"
	"github.com/besmiralia/skiptrace/internal/store"
)

func writePassRecord(t *testing.T, dir, cfgPath string) {
	t.Helper()
	cfg, _ := config.Load(cfgPath)
	st, err := store.OpenLocal(config.ResolveStorePath(cfg, dir))
	if err != nil {
		t.Fatal(err)
	}
	key, _ := st.HMACKey()
	cmd := model.Command{Name: "c1", Argv: []string{"true"}, Cwd: "."}
	b := record.NewBuilder(dir, cfg)
	b.Observer = "strace"
	f := filepath.Join(dir, "input.txt")
	b.AddEvents(model.Event{Kind: "open", Path: f})
	rec, err := b.Build(cmd, envkey.BuildEnvMap(key, &cfg.Env), 0, time.Millisecond, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	rec.Observer.Complete = true
	if err := st.WriteRecord(rec); err != nil {
		t.Fatal(err)
	}
}

func TestOverheadBudgetForcesRunAll(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "skiptrace.json")
	testsPath := filepath.Join(dir, "tests.json")
	_ = os.WriteFile(cfgPath, []byte(`{
  "version": 1,
  "tests": "tests.json",
  "store": { "path": ".skiptrace/store" },
  "overhead": { "max_prepare": "1ns", "max_ratio": 0.10, "on_exceed": "run-all" },
  "observer": { "kind": "auto" }
}`), 0644)
	_ = os.WriteFile(filepath.Join(dir, "input.txt"), []byte("x"), 0644)
	_ = os.WriteFile(testsPath, []byte(`{"commands":[{"name":"c1","argv":["true"],"cwd":"."}]}`), 0644)
	writePassRecord(t, dir, cfgPath)

	ctx := context.Background()
	res, err := engine.Run(ctx, engine.Options{
		ConfigPath: cfgPath, RepoRoot: dir, Mode: "run",
		PrepareSleep: 2 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Items {
		if it.Skipped {
			t.Fatalf("expected run-all on budget exceed, got skip for %s", it.Name)
		}
	}
	if !res.OverheadExceeded {
		t.Fatal("expected OverheadExceeded flag")
	}
}

func TestRaisedBudgetAllowsSkip(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "skiptrace.json")
	testsPath := filepath.Join(dir, "tests.json")
	_ = os.WriteFile(cfgPath, []byte(`{
  "version": 1,
  "tests": "tests.json",
  "store": { "path": ".skiptrace/store" },
  "overhead": { "max_prepare": "1h", "max_ratio": 100 },
  "observer": { "kind": "auto" }
}`), 0644)
	_ = os.WriteFile(filepath.Join(dir, "input.txt"), []byte("x"), 0644)
	_ = os.WriteFile(testsPath, []byte(`{"commands":[{"name":"c1","argv":["true"],"cwd":"."}]}`), 0644)
	writePassRecord(t, dir, cfgPath)
	ctx := context.Background()
	res, err := engine.Run(ctx, engine.Options{ConfigPath: cfgPath, RepoRoot: dir, Mode: "run"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || !res.Items[0].Skipped {
		t.Fatalf("expected skip, got %+v", res.Items)
	}
}

func TestComputeLimitUsesTFull(t *testing.T) {
	cfg := config.Default()
	oh := overhead.SettingsFromConfig(cfg, 0, false)
	limit := oh.ComputeLimit(4, 60000, 2)
	if limit != 5*time.Second {
		t.Fatalf("want 5s cap, got %v", limit)
	}
	// 30% of 10s is under the 5s cap, so the ratio is the budget.
	under := oh.ComputeLimit(4, 10000, 2)
	if under != 3*time.Second {
		t.Fatalf("want 3s ratio, got %v", under)
	}
}
