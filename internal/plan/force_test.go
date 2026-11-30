package plan

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/envkey"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/record"
	"github.com/besmiralia/skiptrace/internal/store"
)

func TestForceRunIgnoresAMatchingRecord(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenLocal(filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := st.HMACKey()
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cmd := model.Command{Name: "go/a", Argv: []string{"go", "test", "-count=1", "./a"}, Cwd: "."}
	env := envkey.BuildEnvMap(key, &cfg.Env)
	b := record.NewBuilder(dir, cfg)
	b.Observer = "strace"
	rec, err := b.Build(cmd, env, 0, time.Millisecond, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.WriteRecord(rec); err != nil {
		t.Fatal(err)
	}

	matched, err := Plan(cmd, st, dir, key, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if matched.Decision != DecisionSkip {
		t.Fatalf("matching record should skip, got %s %s", matched.Decision, matched.Reason)
	}

	cmd.ForceRun = true
	forced, err := Plan(cmd, st, dir, key, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if forced.Decision != DecisionRun || forced.Reason != "always_run" {
		t.Fatalf("ForceRun: %s %s", forced.Decision, forced.Reason)
	}
}
