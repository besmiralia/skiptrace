package engine_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/besmiralia/skiptrace/internal/engine"
	"github.com/besmiralia/skiptrace/internal/expand"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/observe"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

func TestFileSelectorSkipsUnchangedFile(t *testing.T) {
	root := t.TempDir()
	if observe.NewStrace("strace").Probe(root) != nil {
		t.Skip("strace is not available")
	}
	for _, rel := range []string{"src/a.js", "src/b.js", "a.test.js", "b.test.js"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(rel)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), []byte("v1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	report := filepath.Join(t.TempDir(), "report.json")
	script := filepath.Join(root, "run.sh")
	body := "#!/bin/sh\ncat src/a.js src/b.js a.test.js b.test.js >/dev/null\ncat > " + report + " <<'EOF'\n" +
		`{"a.test.js":{"paths":["src/a.js"],"passed":true,"statusKnown":true},"b.test.js":{"paths":["src/b.js"],"passed":true,"statusKnown":true}}` +
		"\nEOF\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(root, "skiptrace.json")
	if err := os.WriteFile(cfgPath, []byte(`{
	  "version": 1,
	  "tests": "tests.json",
	  "store": { "path": ".skiptrace/store" },
	  "observer": { "kind": "strace" }
	}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "tests.json"), []byte(`{"commands":[
	  {"name":"web","argv":["jsselect"],"cwd":"."}
	]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	fac := expand.NewFactory(fakeSelector{report: report, script: script})
	opts := func(mode string) engine.Options {
		return engine.Options{
			ConfigPath: cfgPath, RepoRoot: root, Observer: "strace", Mode: mode, Factory: fac,
			NoOverheadBudget: true,
		}
	}
	rec, err := engine.Run(context.Background(), opts("record"))
	if err != nil {
		t.Fatal(err)
	}
	if !rec.AllPassed || len(rec.Items) != 2 {
		t.Fatalf("record: %+v", rec.Items)
	}
	for _, it := range rec.Items {
		if !it.Passed || !it.Recorded {
			t.Fatalf("record item: %+v", it)
		}
	}
	same, err := engine.Run(context.Background(), opts("run"))
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range same.Items {
		if !it.Skipped {
			t.Fatalf("unchanged should skip: %+v", it)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "src/a.js"), []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	edited, err := engine.Run(context.Background(), opts("run"))
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*engine.CommandResult{}
	for _, it := range edited.Items {
		byName[it.Name] = it
	}
	if a := byName["web/a.test.js"]; a == nil || a.Skipped || !a.Passed {
		t.Fatalf("edited file: %+v", a)
	}
	if b := byName["web/b.test.js"]; b == nil || !b.Skipped {
		t.Fatalf("untouched file: %+v", b)
	}
}

type fakeSelector struct {
	report string
	script string
}

func (fakeSelector) ID() string { return "jsselect" }

func (fakeSelector) Applies(argv []string) bool {
	return len(argv) > 0 && argv[0] == "jsselect"
}

func (fakeSelector) Expand(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error) {
	return []model.Command{cmd}, nil
}

func (f fakeSelector) Select(ctx context.Context, repoRoot string, cmd model.Command) (strategy.FileRun, bool, error) {
	return strategy.FileRun{
		Files:      []string{"a.test.js", "b.test.js"},
		ReportPath: f.report,
		Argv: func(files []string) []string {
			return []string{"/bin/sh", f.script}
		},
	}, true, nil
}

func (fakeSelector) Collect(reportPath string) (map[string]strategy.FileFacts, bool) {
	b, err := os.ReadFile(reportPath)
	if err != nil {
		return nil, false
	}
	var raw map[string]struct {
		Paths       []string `json:"paths"`
		Passed      bool     `json:"passed"`
		StatusKnown bool     `json:"statusKnown"`
	}
	if json.Unmarshal(b, &raw) != nil {
		return nil, false
	}
	out := make(map[string]strategy.FileFacts, len(raw))
	for name, facts := range raw {
		out[name] = strategy.FileFacts{Paths: facts.Paths, Passed: facts.Passed, StatusKnown: facts.StatusKnown}
	}
	return out, true
}
