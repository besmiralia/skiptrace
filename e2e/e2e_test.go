package e2e_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/besmiralia/skiptrace/internal/engine"
	"github.com/besmiralia/skiptrace/internal/observe"
)

func TestMain(m *testing.M) {
	if wd, err := os.Getwd(); err == nil && filepath.Base(wd) == "e2e" {
		_ = os.Chdir("..")
	}
	os.Exit(m.Run())
}

func requireStrace(t *testing.T) {
	t.Helper()
	if !observe.StraceIntegrationEnabled() {
		t.Skip("strace probe unavailable — install strace (CI ubuntu-latest does)")
	}
}

func copyFixture(t *testing.T, lang string) string {
	t.Helper()
	src := filepath.Join("testdata", "fixtures", lang)
	dst := t.TempDir()
	if err := copyDir(src, dst); err != nil {
		t.Fatal(err)
	}
	return dst
}

func copyDir(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		if strings.Contains(rel, ".skiptrace") {
			return nil
		}
		out := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		f, err := os.Create(out)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = io.Copy(f, in)
		return err
	})
}

func requireNode24(t *testing.T) {
	t.Helper()
	out, err := exec.Command("node", "-p", "process.versions.node").Output()
	if err != nil {
		t.Fatalf("node 24 is required: %v", err)
	}
	ver := strings.TrimSpace(string(out))
	major, _, _ := strings.Cut(ver, ".")
	if major != "24" {
		t.Fatalf("node 24 is required, found %s", ver)
	}
}

func requireOnPath(t *testing.T, name string) {
	t.Helper()
	if _, err := exec.LookPath(name); err != nil {
		t.Fatalf("%s is required on PATH", name)
	}
}

// requireJSFixtureTools is the toolchain for the node and typescript fixtures:
// Node 24, npm, pnpm, and Yarn Classic. Yarn Berry is a separate fixture.
func requireJSFixtureTools(t *testing.T) {
	t.Helper()
	requireStrace(t)
	requireNode24(t)
	requireOnPath(t, "npm")
	requireOnPath(t, "pnpm")
	requireOnPath(t, "yarn")
	out, err := exec.Command("yarn", "--version").Output()
	if err != nil {
		t.Fatalf("yarn --version: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(out)), "1.") {
		t.Fatalf("node and typescript fixtures run Yarn Classic (1.x); found %s", strings.TrimSpace(string(out)))
	}
}

func requireYarnBerry(t *testing.T) {
	t.Helper()
	requireStrace(t)
	requireNode24(t)
	requireOnPath(t, "corepack")
}

func requireFixtureTools(t *testing.T, lang string) {
	t.Helper()
	switch lang {
	case "node", "typescript":
		requireJSFixtureTools(t)
	case "yarn-berry":
		requireYarnBerry(t)
	default:
		requireStrace(t)
	}
}

func TestStraceRecordThenSkip(t *testing.T) {
	requireStrace(t)
	for _, lang := range []string{"go", "python", "java", "node", "typescript", "yarn-berry"} {
		t.Run(lang, func(t *testing.T) {
			requireFixtureTools(t, lang)
			root := copyFixture(t, lang)
			cfg := filepath.Join(root, "skiptrace.json")
			ctx := context.Background()
			rec, err := engine.Run(ctx, engine.Options{
				ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "record",
			})
			if err != nil {
				t.Fatalf("record: %v", err)
			}
			for _, it := range rec.Items {
				if !it.Recorded {
					t.Fatalf("record not stored for %s (exit %d passed %v reason %s)", it.Name, it.ExitCode, it.Passed, it.Reason)
				}
			}
			res, err := engine.Run(ctx, engine.Options{
				ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "run",
			})
			if err != nil {
				t.Fatalf("run: %v", err)
			}
			for _, it := range res.Items {
				if !it.Skipped {
					t.Fatalf("%s: expected skip, got run (%s)", it.Name, it.Reason)
				}
			}
		})
	}
}

func testInputChange(t *testing.T, lang, relFile string, mutate func(path string) error) {
	t.Helper()
	requireStrace(t)
	root := copyFixture(t, lang)
	cfg := filepath.Join(root, "skiptrace.json")
	ctx := context.Background()
	_, err := engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "record"})
	if err != nil {
		t.Fatal(err)
	}
	if err := mutate(filepath.Join(root, relFile)); err != nil {
		t.Fatal(err)
	}
	res, err := engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "run"})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Items {
		if it.Skipped {
			t.Fatalf("%s: must not skip after input change", it.Name)
		}
	}
}

func TestStraceInputChangeNoSkip_Go(t *testing.T) {
	testInputChange(t, "go", "pkg/a.go", func(p string) error {
		b, _ := os.ReadFile(p)
		return os.WriteFile(p, append(b, '\n'), 0644)
	})
}

func TestStraceInputChangeNoSkip_Python(t *testing.T) {
	testInputChange(t, "python", "app.py", func(p string) error {
		b, _ := os.ReadFile(p)
		return os.WriteFile(p, append(b, '\n'), 0644)
	})
}

func TestStraceInputChangeNoSkip_Java(t *testing.T) {
	testInputChange(t, "java", "src/App.java", func(p string) error {
		b, _ := os.ReadFile(p)
		return os.WriteFile(p, append(b, '\n'), 0644)
	})
}

func TestStraceInputChangeNoSkip_Node(t *testing.T) {
	requireJSFixtureTools(t)
	testInputChange(t, "node", "app.js", func(p string) error {
		b, _ := os.ReadFile(p)
		return os.WriteFile(p, append(b, '\n'), 0644)
	})
}

func TestStraceInputChangeNoSkip_TypeScript(t *testing.T) {
	requireJSFixtureTools(t)
	testInputChange(t, "typescript", "app.ts", func(p string) error {
		b, _ := os.ReadFile(p)
		return os.WriteFile(p, append(b, '\n'), 0644)
	})
}

func TestStraceInputChangeNoSkip_YarnBerry(t *testing.T) {
	requireYarnBerry(t)
	testInputChange(t, "yarn-berry", "app.js", func(p string) error {
		b, _ := os.ReadFile(p)
		return os.WriteFile(p, append(b, '\n'), 0644)
	})
}

func testAncestorNewFile(t *testing.T, lang string) {
	t.Helper()
	requireStrace(t)
	root := copyFixture(t, lang)
	cfg := filepath.Join(root, "skiptrace.json")
	ctx := context.Background()
	_, _ = engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "record"})
	_ = os.WriteFile(filepath.Join(root, "conftest.py"), []byte("#"), 0644)
	res, err := engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "run"})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Items {
		if it.Skipped {
			t.Fatal("must not skip after new file in ancestor directory")
		}
	}
}

func TestStraceAncestorNewFileNoSkip_Go(t *testing.T)     { testAncestorNewFile(t, "go") }
func TestStraceAncestorNewFileNoSkip_Python(t *testing.T) { testAncestorNewFile(t, "python") }
func TestStraceAncestorNewFileNoSkip_Java(t *testing.T)   { testAncestorNewFile(t, "java") }

func TestStraceAncestorNewFileNoSkip_Node(t *testing.T) {
	requireJSFixtureTools(t)
	testAncestorNewFile(t, "node")
}

func TestStraceAncestorNewFileNoSkip_TypeScript(t *testing.T) {
	requireJSFixtureTools(t)
	testAncestorNewFile(t, "typescript")
}

func TestStraceAncestorNewFileNoSkip_YarnBerry(t *testing.T) {
	requireYarnBerry(t)
	testAncestorNewFile(t, "yarn-berry")
}

// A root lockfile is an input of every command, including a Go test that
// never opens it. npm, pnpm, and Yarn each have their own filename.
func TestStraceJSLockfileChangeRerunsUnrelatedCommand(t *testing.T) {
	requireStrace(t)
	for _, name := range []string{"package-lock.json", "pnpm-lock.yaml", "yarn.lock", "package.json"} {
		t.Run(name, func(t *testing.T) {
			root := copyFixture(t, "go")
			path := filepath.Join(root, name)
			if err := os.WriteFile(path, []byte("lock v1\n"), 0644); err != nil {
				t.Fatal(err)
			}
			cfg := filepath.Join(root, "skiptrace.json")
			ctx := context.Background()
			rec, err := engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "record"})
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range rec.Items {
				if !it.Recorded {
					t.Fatalf("record not stored for %s", it.Name)
				}
			}
			if err := os.WriteFile(path, []byte("lock v2\n"), 0644); err != nil {
				t.Fatal(err)
			}
			res, err := engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "run"})
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range res.Items {
				if it.Skipped {
					t.Fatalf("%s skipped after %s changed", it.Name, name)
				}
			}
		})
	}
}

func TestStraceNodeLockfileChangeRerunsEveryCommand(t *testing.T) {
	requireJSFixtureTools(t)
	for _, name := range []string{"package-lock.json", "pnpm-lock.yaml", "yarn.lock"} {
		t.Run(name, func(t *testing.T) {
			root := copyFixture(t, "node")
			cfg := filepath.Join(root, "skiptrace.json")
			ctx := context.Background()
			rec, err := engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "record"})
			if err != nil {
				t.Fatal(err)
			}
			for _, it := range rec.Items {
				if !it.Recorded {
					t.Fatalf("record not stored for %s (%s)", it.Name, it.Reason)
				}
			}
			path := filepath.Join(root, name)
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(b, '\n'), 0644); err != nil {
				t.Fatal(err)
			}
			res, err := engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "run"})
			if err != nil {
				t.Fatal(err)
			}
			if len(res.Items) < 2 {
				t.Fatalf("expected every package-manager command, got %d", len(res.Items))
			}
			for _, it := range res.Items {
				if it.Skipped {
					t.Fatalf("%s skipped after %s changed", it.Name, name)
				}
			}
		})
	}
}

func TestIncompleteObserverAfterRecordNoSkipNoStore(t *testing.T) {
	requireStrace(t)
	root := copyFixture(t, "go")
	cfg := filepath.Join(root, "skiptrace.json")
	ctx := context.Background()
	rec, err := engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "record"})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range rec.Items {
		if !it.Recorded {
			t.Fatal("need complete strace record first")
		}
	}
	run, err := engine.Run(ctx, engine.Options{
		ConfigPath: cfg, RepoRoot: root, Observer: "fanotify-helper", Mode: "run",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range run.Items {
		if it.Skipped {
			t.Fatal("incomplete observer must not skip when run would observe")
		}
	}
	incompRec, err := engine.Run(ctx, engine.Options{
		ConfigPath: cfg, RepoRoot: root, Observer: "fanotify-helper", Mode: "record",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range incompRec.Items {
		if it.Recorded {
			t.Fatal("incomplete observation must not store record")
		}
	}
}

func goSplitModule(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeRepoFile(t, root, "go.mod", "module example.com/split\n\ngo 1.22\n")
	writeRepoFile(t, root, "a/a.go", "package a\n\nfunc A() int { return 1 }\n")
	writeRepoFile(t, root, "a/a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tif A() != 1 {\n\t\tt.Fatal()\n\t}\n}\n")
	writeRepoFile(t, root, "b/b.go", "package b\n\nimport \"example.com/split/lib\"\n\nfunc B() int { return lib.L() }\n")
	writeRepoFile(t, root, "b/b_test.go", "package b\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {\n\tif B() != 2 {\n\t\tt.Fatal(B())\n\t}\n}\n")
	writeRepoFile(t, root, "lib/lib.go", "package lib\n\nfunc L() int { return 2 }\n")
	writeRepoFile(t, root, "skiptrace.json", `{
  "version": 1,
  "tests": "tests.json",
  "store": {"path": ".skiptrace/store"},
  "observer": {"kind": "strace"}
}
`)
	writeRepoFile(t, root, "tests.json", `{
  "commands": [
    {"name": "go", "argv": ["go", "test", "-count=1", "./..."], "cwd": "."}
  ]
}
`)
	return root
}

func writeRepoFile(t *testing.T, root, rel, body string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func runSkiptrace(t *testing.T, root, mode string) *engine.RunResult {
	t.Helper()
	res, err := engine.Run(context.Background(), engine.Options{
		ConfigPath: filepath.Join(root, "skiptrace.json"),
		RepoRoot:   root,
		Observer:   "strace",
		Mode:       mode,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func decisions(res *engine.RunResult) map[string]bool {
	out := map[string]bool{}
	for _, it := range res.Items {
		out[it.Name] = it.Skipped
	}
	return out
}

func TestGoPackagesSkipIndependently(t *testing.T) {
	requireStrace(t)

	t.Run("clean", func(t *testing.T) {
		root := goSplitModule(t)
		rec := runSkiptrace(t, root, "record")
		got := decisions(rec)
		if len(got) != 2 || got["go/a"] || got["go/b"] {
			t.Fatalf("record: %+v", rec.Items)
		}
		for _, it := range rec.Items {
			if !it.Recorded || !it.Passed {
				t.Fatalf("record item: %+v", it)
			}
		}
		run := runSkiptrace(t, root, "run")
		got = decisions(run)
		if !got["go/a"] || !got["go/b"] || len(got) != 2 {
			t.Fatalf("clean run: %+v", run.Items)
		}
	})

	t.Run("edit sibling", func(t *testing.T) {
		root := goSplitModule(t)
		runSkiptrace(t, root, "record")
		b, err := os.ReadFile(filepath.Join(root, "a", "a.go"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "a", "a.go"), append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		got := decisions(runSkiptrace(t, root, "run"))
		if got["go/a"] || !got["go/b"] {
			t.Fatalf("sibling edit: %#v", got)
		}
	})

	t.Run("edit dependency", func(t *testing.T) {
		root := goSplitModule(t)
		runSkiptrace(t, root, "record")
		b, err := os.ReadFile(filepath.Join(root, "lib", "lib.go"))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "lib", "lib.go"), append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		got := decisions(runSkiptrace(t, root, "run"))
		if !got["go/a"] || got["go/b"] {
			t.Fatalf("dependency edit: %#v", got)
		}
	})

	t.Run("new package", func(t *testing.T) {
		root := goSplitModule(t)
		runSkiptrace(t, root, "record")
		writeRepoFile(t, root, "c/c.go", "package c\n\nfunc C() int { return 1 }\n")
		writeRepoFile(t, root, "c/c_test.go", "package c\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) {\n\tif C() != 1 {\n\t\tt.Fatal()\n\t}\n}\n")
		got := decisions(runSkiptrace(t, root, "run"))
		if _, ok := got["go/a"]; !ok {
			t.Fatalf("lost go/a: %#v", got)
		}
		if _, ok := got["go/b"]; !ok {
			t.Fatalf("lost go/b: %#v", got)
		}
		skipped, ok := got["go/c"]
		if !ok || skipped {
			t.Fatalf("new package: %#v", got)
		}
	})

	t.Run("always skip parent", func(t *testing.T) {
		root := goSplitModule(t)
		writeRepoFile(t, root, "skiptrace.json", `{
  "version": 1,
  "tests": "tests.json",
  "store": {"path": ".skiptrace/store"},
  "observer": {"kind": "strace"},
  "always_skip": ["go"]
}
`)
		res := runSkiptrace(t, root, "run")
		if len(res.Items) != 1 || res.Items[0].Name != "go" || !res.Items[0].Skipped {
			t.Fatalf("always_skip parent: %+v", res.Items)
		}
	})

	t.Run("always run parent", func(t *testing.T) {
		root := goSplitModule(t)
		runSkiptrace(t, root, "record")
		writeRepoFile(t, root, "skiptrace.json", `{
  "version": 1,
  "tests": "tests.json",
  "store": {"path": ".skiptrace/store"},
  "observer": {"kind": "strace"},
  "always_run": ["go"]
}
`)
		got := decisions(runSkiptrace(t, root, "run"))
		if got["go/a"] || got["go/b"] || len(got) != 2 {
			t.Fatalf("always_run parent: %#v", got)
		}
	})
}

func TestPythonFilesSkipIndependently(t *testing.T) {
	requireStrace(t)
	if _, err := exec.LookPath("python3"); err != nil {
		t.Fatal("python3 is required")
	}
	root := t.TempDir()
	writeRepoFile(t, root, "data.txt", "1\n")
	writeRepoFile(t, root, "tests/__init__.py", "")
	writeRepoFile(t, root, "tests/test_a.py", `import pathlib
import unittest

class A(unittest.TestCase):
    def test_a(self):
        pathlib.Path(__file__).resolve().parents[1].joinpath("data.txt").read_bytes()
`)
	writeRepoFile(t, root, "tests/test_b.py", `import unittest

class B(unittest.TestCase):
    def test_b(self):
        self.assertEqual(1, 1)
`)
	writeRepoFile(t, root, "skiptrace.json", `{
  "version": 1,
  "tests": "tests.json",
  "store": {"path": ".skiptrace/store"},
  "observer": {"kind": "strace"}
}
`)
	writeRepoFile(t, root, "tests.json", `{
  "commands": [
    {"name": "py", "argv": ["python3", "-m", "unittest", "discover", "-s", "tests", "-t", ".", "-q"], "cwd": "."}
  ]
}
`)
	rec := runSkiptrace(t, root, "record")
	got := decisions(rec)
	if len(got) != 2 || got["py/tests/test_a.py"] || got["py/tests/test_b.py"] {
		t.Fatalf("record: %+v", rec.Items)
	}
	run := runSkiptrace(t, root, "run")
	got = decisions(run)
	if !got["py/tests/test_a.py"] || !got["py/tests/test_b.py"] {
		t.Fatalf("clean run: %+v", run.Items)
	}
	writeRepoFile(t, root, "data.txt", "2\n")
	got = decisions(runSkiptrace(t, root, "run"))
	if got["py/tests/test_a.py"] || !got["py/tests/test_b.py"] {
		t.Fatalf("data edit: %#v", got)
	}
}

func TestNodeFilesSkipIndependently(t *testing.T) {
	requireStrace(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is required")
	}
	root := t.TempDir()
	writeRepoFile(t, root, "lib.js", "module.exports = { n: 1 };\n")
	writeRepoFile(t, root, "test/a.test.js", `const test = require("node:test");
const assert = require("node:assert");
const lib = require("../lib.js");
test("a", () => {
  assert.strictEqual(lib.n, 1);
});
`)
	writeRepoFile(t, root, "test/b.test.js", `const test = require("node:test");
const assert = require("node:assert");
test("b", () => {
  assert.strictEqual(1, 1);
});
`)
	writeRepoFile(t, root, "skiptrace.json", `{
  "version": 1,
  "tests": "tests.json",
  "store": {"path": ".skiptrace/store"},
  "observer": {"kind": "strace"}
}
`)
	writeRepoFile(t, root, "tests.json", `{
  "commands": [
    {"name": "node", "argv": ["node", "--test"], "cwd": "."}
  ]
}
`)
	rec := runSkiptrace(t, root, "record")
	got := decisions(rec)
	if len(got) != 2 || got["node/test/a.test.js"] || got["node/test/b.test.js"] {
		t.Fatalf("record: %+v", rec.Items)
	}
	run := runSkiptrace(t, root, "run")
	got = decisions(run)
	if !got["node/test/a.test.js"] || !got["node/test/b.test.js"] {
		t.Fatalf("clean run: %+v", run.Items)
	}
	writeRepoFile(t, root, "lib.js", "module.exports = { n: 1 };\n\n")
	got = decisions(runSkiptrace(t, root, "run"))
	if got["node/test/a.test.js"] || !got["node/test/b.test.js"] {
		t.Fatalf("lib edit: %#v", got)
	}
}

func TestBuiltCLI(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "skiptrace")
	out, err := exec.Command("go", "build", "-o", bin, "./cmd/skiptrace").CombinedOutput()
	if err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	if err := exec.Command(bin, "version").Run(); err != nil {
		t.Fatal(err)
	}
}
