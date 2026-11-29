package plan_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/envkey"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/plan"
	"github.com/besmiralia/skiptrace/internal/record"
	"github.com/besmiralia/skiptrace/internal/store"
)

func TestGCUnreadableFileDoesNotEnableSkip(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenLocal(filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	key, _ := st.HMACKey()
	cfg := config.Default()
	cmd := model.Command{Name: "unit", Argv: []string{"true"}, Cwd: "."}
	env := envkey.BuildEnvMap(key, &cfg.Env)
	src := filepath.Join(dir, "f")
	if err := os.WriteFile(src, []byte("v1"), 0644); err != nil {
		t.Fatal(err)
	}
	b := record.NewBuilder(dir, cfg)
	b.Observer = "strace"
	b.AddEvents(model.Event{Kind: "open", Path: src})
	rec, err := b.Build(cmd, env, 0, time.Millisecond, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	rec.Observer.Complete = true
	rec.Result.Status = "pass"
	if err := st.WriteRecord(rec); err != nil {
		t.Fatal(err)
	}
	junk := store.FormatRecordPath(st.Root(), rec.CommandKey, rec.CreatedAt.Add(time.Second), rec.ID)
	if err := os.WriteFile(junk, []byte("not a gzip record"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := st.GC(store.GCOptions{KeepPerCommand: 8, KeepInputSets: 8}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(junk); err != nil {
		t.Fatalf("GC removed or hid unreadable record: %v", err)
	}
	item, err := plan.Plan(cmd, st, dir, key, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if item.Decision == plan.DecisionSkip {
		t.Fatalf("unreadable record must not allow a skip, reason=%s", item.Reason)
	}
	if item.Reason != "store_corrupt" {
		t.Fatalf("reason=%s want store_corrupt", item.Reason)
	}
}

func TestCorruptRecordForcesRunNotSkip(t *testing.T) {
	dir := t.TempDir()
	st, err := store.OpenLocal(filepath.Join(dir, "store"))
	if err != nil {
		t.Fatal(err)
	}
	key, _ := st.HMACKey()
	cfg := config.Default()
	cmd := model.Command{Name: "unit", Argv: []string{"true"}, Cwd: "."}
	env := envkey.BuildEnvMap(key, &cfg.Env)
	src := filepath.Join(dir, "f")
	_ = os.WriteFile(src, []byte("v1"), 0644)

	makeRec := func(status string, code int) *model.Record {
		b := record.NewBuilder(dir, cfg)
		b.Observer = "strace"
		b.AddEvents(model.Event{Kind: "open", Path: src})
		rec, err := b.Build(cmd, env, code, time.Millisecond, nil, nil, "")
		if err != nil {
			t.Fatal(err)
		}
		rec.Observer.Complete = true
		rec.Result.Status = status
		return rec
	}
	failRec := makeRec("fail", 1)
	if err := st.WriteRecord(failRec); err != nil {
		t.Fatal(err)
	}
	passRec := makeRec("pass", 0)
	if err := st.WriteRecord(passRec); err != nil {
		t.Fatal(err)
	}

	failPath := store.FormatRecordPath(st.Root(), failRec.CommandKey, failRec.CreatedAt, failRec.ID)
	_ = os.WriteFile(failPath, []byte("corrupt"), 0644)

	item, err := plan.Plan(cmd, st, dir, key, cfg, "")
	if err != nil {
		t.Fatal(err)
	}
	if item.Decision == plan.DecisionSkip {
		t.Fatalf("corrupt store must not skip, reason=%s", item.Reason)
	}
	if item.Reason != "store_corrupt" {
		t.Fatalf("reason=%s want store_corrupt", item.Reason)
	}
}
