package record_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/observe"
	"github.com/besmiralia/skiptrace/internal/record"
)

func TestAncestorDirectoryNewFileInvalidates(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "pkg")
	if err := os.MkdirAll(sub, 0755); err != nil {
		t.Fatal(err)
	}
	mainGo := filepath.Join(sub, "main.go")
	if err := os.WriteFile(mainGo, []byte("package pkg\n"), 0644); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	b := record.NewBuilder(dir, cfg)
	b.Observer = "fake"
	b.AddEvents(observe.WalkRepoOpen(dir, "pkg/main.go"))
	cmd := model.Command{Name: "t", Argv: []string{"true"}, Cwd: "."}
	rec, err := b.Build(cmd, map[string]string{}, 0, time.Millisecond, nil, nil, "")
	if err != nil || !rec.Observer.Complete {
		t.Fatalf("build: %v complete=%v", err, rec.Observer.Complete)
	}
	if err := os.WriteFile(filepath.Join(dir, "conftest.py"), []byte("#"), 0644); err != nil {
		t.Fatal(err)
	}
	m, err := record.FirstMismatch(dir, cfg, rec.Inputs)
	if err != nil {
		t.Fatal(err)
	}
	if m == nil {
		t.Fatal("expected mismatch after new file in ancestor directory")
	}
}

func TestSiblingPrefixNotAnInput(t *testing.T) {
	dir := t.TempDir()
	repo := filepath.Join(dir, "repo")
	other := filepath.Join(dir, "repo-other")
	if err := os.MkdirAll(repo, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(other, 0755); err != nil {
		t.Fatal(err)
	}
	inside := filepath.Join(repo, "a.go")
	sibling := filepath.Join(other, "b.go")
	if err := os.WriteFile(inside, []byte("a"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sibling, []byte("b"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	b := record.NewBuilder(repo, cfg)
	b.Observer = "strace"
	b.AddEvents(
		model.Event{Kind: "open", Path: inside},
		model.Event{Kind: "open", Path: sibling},
	)
	cmd := model.Command{Name: "t", Argv: []string{"true"}, Cwd: "."}
	rec, err := b.Build(cmd, map[string]string{}, 0, time.Millisecond, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range rec.Inputs {
		if strings.Contains(in.Path, "repo-other") || strings.Contains(in.Path, "..") {
			t.Fatalf("sibling stored in complete record: %+v", in)
		}
	}
}

func TestJSLockfileChangeInvalidatesCommandThatDidNotOpenIt(t *testing.T) {
	for _, name := range []string{"package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			src := filepath.Join(dir, "app.js")
			if err := os.WriteFile(src, []byte("function hello(){return 1}\n"), 0644); err != nil {
				t.Fatal(err)
			}
			lock := filepath.Join(dir, name)
			if err := os.WriteFile(lock, []byte("v1\n"), 0644); err != nil {
				t.Fatal(err)
			}
			cfg := config.Default()
			b := record.NewBuilder(dir, cfg)
			b.Observer = "strace"
			b.AddEvents(model.Event{Kind: "open", Path: src})
			cmd := model.Command{Name: "go/pkg", Argv: []string{"go", "test", "./pkg"}, Cwd: "."}
			rec, err := b.Build(cmd, map[string]string{}, 0, time.Millisecond, nil, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, in := range rec.Inputs {
				if in.Kind == "file" && strings.HasSuffix(in.Path, name) {
					found = true
				}
			}
			if !found {
				t.Fatalf("%s was not recorded for a command that did not open it", name)
			}
			if err := os.WriteFile(lock, []byte("v2\n"), 0644); err != nil {
				t.Fatal(err)
			}
			m, err := record.FirstMismatch(dir, cfg, rec.Inputs)
			if err != nil {
				t.Fatal(err)
			}
			if m == nil {
				t.Fatalf("editing %s must invalidate the command", name)
			}
		})
	}
}

func TestAbsentJSLockfileIsNotAnInput(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "app.js")
	if err := os.WriteFile(src, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	b := record.NewBuilder(dir, cfg)
	b.AddEvents(model.Event{Kind: "open", Path: src})
	cmd := model.Command{Name: "t", Argv: []string{"true"}, Cwd: "."}
	rec, err := b.Build(cmd, map[string]string{}, 0, time.Millisecond, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range rec.Inputs {
		base := strings.TrimPrefix(in.Path, "repo:")
		switch base {
		case "package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock":
			t.Fatalf("missing %s stored as an input: %+v", base, in)
		}
	}
}

func TestIncompleteObserverNeverStoredAsComplete(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Default()
	b := record.NewBuilder(dir, cfg)
	b.MarkIncomplete("overflow")
	cmd := model.Command{Name: "t", Argv: []string{"true"}, Cwd: "."}
	rec, err := b.Build(cmd, map[string]string{}, 0, time.Millisecond, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Observer.Complete {
		t.Fatal("expected incomplete record")
	}
}

func TestViteCacheDirsDoNotInvalidateNodeModulesListing(t *testing.T) {
	dir := t.TempDir()
	nm := filepath.Join(dir, "apps", "web", "node_modules")
	pkg := filepath.Join(nm, "zustand")
	if err := os.MkdirAll(pkg, 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(pkg, "index.js")
	if err := os.WriteFile(src, []byte("export {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	vite := filepath.Join(nm, ".vite")
	temp := filepath.Join(nm, ".vite-temp")
	if err := os.MkdirAll(vite, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(temp, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vite, "results.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(temp, "vitest.config.ts.timestamp-1.mjs"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// A config that replaces outputs must still ignore the built-in caches.
	cfg := config.Default()
	cfg.Outputs = []string{"dist/**"}
	b := record.NewBuilder(dir, cfg)
	b.AddEvents(
		model.Event{Kind: "open", Path: src},
		model.Event{Kind: "open", Path: filepath.Join(vite, "results.json")},
		model.Event{Kind: "dir", Path: nm},
	)
	cmd := model.Command{Name: "web", Argv: []string{"pnpm", "test"}, Cwd: "apps/web"}
	rec, err := b.Build(cmd, map[string]string{}, 0, time.Millisecond, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range rec.Inputs {
		if strings.Contains(in.Path, ".vite") {
			t.Fatalf("vite cache stored as an input: %+v", in)
		}
	}
	if err := os.RemoveAll(vite); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(temp); err != nil {
		t.Fatal(err)
	}
	m, err := record.FirstMismatch(dir, cfg, rec.Inputs)
	if err != nil {
		t.Fatal(err)
	}
	if m != nil {
		t.Fatalf("removing vite caches mismatched %s %s", m.Kind, m.Path)
	}
	if err := os.WriteFile(src, []byte("export { x }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	m, err = record.FirstMismatch(dir, cfg, rec.Inputs)
	if err != nil {
		t.Fatal(err)
	}
	if m == nil {
		t.Fatal("a dependency file change must still invalidate the command")
	}
}
