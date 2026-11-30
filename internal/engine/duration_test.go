//go:build skiptrace_fake

package engine_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/besmiralia/skiptrace/internal/engine"
)

func TestRunRecordsCommandDuration(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "skiptrace.json")
	if err := os.WriteFile(cfgPath, []byte(`{
  "version": 1,
  "tests": "tests.json",
  "store": { "path": ".skiptrace/store" },
  "observer": { "kind": "fake" },
  "always_skip": ["skip-me"]
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tests.json"), []byte(`{"commands":[
	  {"name":"nap","argv":["sleep","0.05"],"cwd":"."},
	  {"name":"skip-me","argv":["true"],"cwd":"."}
	]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := engine.Run(context.Background(), engine.Options{
		ConfigPath: cfgPath,
		RepoRoot:   dir,
		Observer:   "fake",
		Mode:       "run",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.TotalMS <= 0 {
		t.Fatalf("TotalMS = %d", res.TotalMS)
	}
	if len(res.Items) != 2 {
		t.Fatalf("items: %+v", res.Items)
	}
	nap := res.Items[0]
	if nap.Skipped || !nap.Passed {
		t.Fatalf("nap: %+v", nap)
	}
	if nap.DurationMS < 40 {
		t.Fatalf("nap duration %dms", nap.DurationMS)
	}
	if res.TotalMS < nap.DurationMS {
		t.Fatalf("total %dms < command %dms", res.TotalMS, nap.DurationMS)
	}
	skipped := res.Items[1]
	if !skipped.Skipped || skipped.DurationMS != 0 {
		t.Fatalf("skipped command: %+v", skipped)
	}
}
