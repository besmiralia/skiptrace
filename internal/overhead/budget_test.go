package overhead_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/engine"
	"github.com/besmiralia/skiptrace/internal/overhead"
)

func TestOverheadBudgetForcesRunAll(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "skiptrace.json")
	testsPath := filepath.Join(dir, "tests.json")
	_ = os.WriteFile(cfgPath, []byte(`{
  "version": 1,
  "tests": "tests.json",
  "store": { "path": ".skiptrace/store" },
  "overhead": { "max_prepare": "1ns", "max_ratio": 0.10, "on_exceed": "run-all" },
  "observer": { "kind": "fake" }
}`), 0644)
	input := filepath.Join(dir, "input.txt")
	_ = os.WriteFile(input, []byte("x"), 0644)
	_ = os.WriteFile(testsPath, []byte(`{"commands":[{"name":"c1","argv":["cat","input.txt"],"cwd":".","witness":["input.txt"]}]}`), 0644)

	ctx := context.Background()
	_, err := engine.Run(ctx, engine.Options{ConfigPath: cfgPath, RepoRoot: dir, Observer: "fake", Mode: "record"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := engine.Run(ctx, engine.Options{
		ConfigPath: cfgPath, RepoRoot: dir, Observer: "fake", Mode: "run",
		PrepareSleep: 2 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Items {
		if it.Skipped {
			t.Fatalf("expected run-all on budget exceed, got skip for %s", it.Name)
		}
		if it.Reason != "overhead_budget" && !res.OverheadExceeded {
			t.Fatalf("expected overhead_budget reason, got %q", it.Reason)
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
  "observer": { "kind": "fake" }
}`), 0644)
	_ = os.WriteFile(filepath.Join(dir, "input.txt"), []byte("x"), 0644)
	_ = os.WriteFile(testsPath, []byte(`{"commands":[{"name":"c1","argv":["cat","input.txt"],"cwd":".","witness":["input.txt"]}]}`), 0644)
	ctx := context.Background()
	_, _ = engine.Run(ctx, engine.Options{ConfigPath: cfgPath, RepoRoot: dir, Observer: "fake", Mode: "record"})
	res, err := engine.Run(ctx, engine.Options{ConfigPath: cfgPath, RepoRoot: dir, Observer: "fake", Mode: "run"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(res.Items))
	}
	if !res.Items[0].Skipped {
		t.Fatalf("expected skip with raised budget, got run reason=%q overhead=%v", res.Items[0].Reason, res.OverheadExceeded)
	}
}

func TestComputeLimitUsesTFull(t *testing.T) {
	cfg := config.Default()
	oh := overhead.SettingsFromConfig(cfg, 0, false)
	limit := oh.ComputeLimit(4, 60000, 2)
	if limit != 5*time.Second {
		t.Fatalf("want 5s cap, got %v", limit)
	}
}