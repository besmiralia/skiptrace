package e2e_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/besmiralia/skiptrace/internal/engine"
	"github.com/besmiralia/skiptrace/internal/observe"
)

// TestVitestFileSelect records one Vitest process, skips unchanged files, and
// reruns only the test that imported an edited module. A second command is
// npm test whose script is vitest run, so the executed process is the vitest
// binary rather than npm. vitest run --coverage stays one result.
func TestVitestFileSelect(t *testing.T) {
	if err := observe.NewStrace("strace").Probe(""); err != nil {
		t.Skipf("strace is not available: %v", err)
	}
	root := t.TempDir()
	writeVitestProject(t, root)
	install := exec.Command("npm", "install", "--silent", "--no-audit", "--no-fund", "vitest@3.2.4")
	install.Dir = root
	install.Env = append(os.Environ(), "CI=true")
	out, err := install.CombinedOutput()
	if err != nil {
		t.Skipf("npm install vitest@3.2.4: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(root, "node_modules", ".bin", "vitest")); err != nil {
		t.Fatalf("vitest binary: %v", err)
	}

	// Applies reads package.json from the process working directory.
	t.Chdir(root)
	t.Setenv("PATH", filepath.Join(root, "node_modules", ".bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	// npm and vitest must not wait on a prompt. The commands under test pass run.
	t.Setenv("CI", "true")

	cfg := filepath.Join(root, "skiptrace.json")
	opts := func(mode string) engine.Options {
		return engine.Options{
			ConfigPath:       cfg,
			RepoRoot:         root,
			Observer:         "strace",
			Mode:             mode,
			NoOverheadBudget: true,
		}
	}
	ctx := context.Background()
	rec, err := engine.Run(ctx, opts("record"))
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	if !rec.AllPassed {
		t.Fatalf("record: %+v", items(rec))
	}
	want := []string{"web/a.test.js", "web/b.test.js", "npm/a.test.js", "npm/b.test.js"}
	got := map[string]*engine.CommandResult{}
	for _, it := range rec.Items {
		got[it.Name] = it
	}
	if len(rec.Items) != len(want) {
		t.Fatalf("record items: %+v", items(rec))
	}
	for _, name := range want {
		it := got[name]
		if it == nil || !it.Passed || !it.Recorded || it.Skipped {
			t.Fatalf("record %s: %+v", name, it)
		}
	}
	marker, err := os.ReadFile(filepath.Join(root, "marker.txt"))
	if err != nil || string(marker) != "marker\n" {
		t.Fatalf("user reporter marker: %v %q", err, marker)
	}

	same, err := engine.Run(ctx, opts("run"))
	if err != nil {
		t.Fatalf("unchanged: %v", err)
	}
	if len(same.Items) != len(want) {
		t.Fatalf("unchanged items: %+v", items(same))
	}
	for _, it := range same.Items {
		if !it.Skipped {
			t.Fatalf("unchanged %s should skip: %+v", it.Name, it)
		}
	}

	only := filepath.Join(root, "src", "only-a.js")
	body, err := os.ReadFile(only)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(only, append(body, []byte("\nexport const touched = true\n")...), 0o644); err != nil {
		t.Fatal(err)
	}
	edited, err := engine.Run(ctx, opts("run"))
	if err != nil {
		t.Fatalf("edited: %v", err)
	}
	byName := map[string]*engine.CommandResult{}
	for _, it := range edited.Items {
		byName[it.Name] = it
	}
	for _, name := range []string{"web/a.test.js", "npm/a.test.js"} {
		it := byName[name]
		if it == nil || it.Skipped || !it.Passed {
			t.Fatalf("importing test %s: %+v", name, it)
		}
	}
	for _, name := range []string{"web/b.test.js", "npm/b.test.js"} {
		it := byName[name]
		if it == nil || !it.Skipped {
			t.Fatalf("untouched test %s: %+v", name, it)
		}
	}

	t.Run("coverage stays whole", func(t *testing.T) {
		if err := os.WriteFile(filepath.Join(root, "tests.coverage.json"), []byte(`{"commands":[
		  {"name":"web","argv":["vitest","run","--coverage"],"cwd":"."}
		]}`), 0o644); err != nil {
			t.Fatal(err)
		}
		coverCfg := filepath.Join(root, "skiptrace.coverage.json")
		if err := os.WriteFile(coverCfg, []byte(`{
		  "version": 1,
		  "tests": "tests.coverage.json",
		  "store": { "path": ".skiptrace/store-coverage" },
		  "observer": { "kind": "strace" }
		}`), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := engine.Run(ctx, engine.Options{
			ConfigPath: coverCfg, RepoRoot: root, Observer: "strace", Mode: "record",
			NoOverheadBudget: true,
		})
		if err != nil {
			t.Fatalf("coverage: %v", err)
		}
		if len(res.Items) != 1 || res.Items[0].Name != "web" {
			t.Fatalf("coverage items: %+v", items(res))
		}
	})
}

func items(res *engine.RunResult) []engine.CommandResult {
	if res == nil {
		return nil
	}
	out := make([]engine.CommandResult, len(res.Items))
	for i, it := range res.Items {
		if it != nil {
			out[i] = *it
		}
	}
	return out
}

func writeVitestProject(t *testing.T, root string) {
	t.Helper()
	files := map[string]string{
		"package.json": `{
		  "name": "vitest-select",
		  "private": true,
		  "scripts": { "test": "vitest run" }
		}`,
		"vitest.config.js": `import { defineConfig } from 'vitest/config'
		export default defineConfig({
		  test: {
		    include: ['a.test.js', 'b.test.js'],
		    reporters: ['default', './marker-reporter.js'],
		  },
		})
		`,
		"marker-reporter.js": `import fs from 'node:fs'
		export default class Marker {
		  onTestRunEnd() {
		    fs.writeFileSync(new URL('./marker.txt', import.meta.url), 'marker\n')
		  }
		}
		`,
		"src/only-a.js": "export const a = 1\n",
		"a.test.js": `import { a } from './src/only-a.js'
		import { expect, test } from 'vitest'
		test('reads only-a', () => {
		  expect(a).toBe(1)
		})
		`,
		"b.test.js": `import { expect, test } from 'vitest'
		test('independent', () => {
		  expect(1).toBe(1)
		})
		`,
		"decoy.test.js": `import { expect, test } from 'vitest'
		test('not selected', () => {
		  expect(1).toBe(1)
		})
		`,
		"skiptrace.json": `{
		  "version": 1,
		  "tests": "tests.json",
		  "store": { "path": ".skiptrace/store" },
		  "observer": { "kind": "strace" }
		}`,
		"tests.json": `{"commands":[
		  {"name":"web","argv":["vitest","run"],"cwd":"."},
		  {"name":"npm","argv":["npm","test"],"cwd":"."}
		]}`,
	}
	for rel, body := range files {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
