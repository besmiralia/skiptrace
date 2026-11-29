package e2e_test

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

func TestStraceRecordThenSkip(t *testing.T) {
	requireStrace(t)
	for _, lang := range []string{"go", "python", "java"} {
		t.Run(lang, func(t *testing.T) {
			root := copyFixture(t, lang)
			cfg := filepath.Join(root, "skiptrace.json")
			ctx := context.Background()
			_, err := engine.Run(ctx, engine.Options{
				ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "record",
			})
			if err != nil {
				t.Fatalf("record: %v", err)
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

func TestStraceInputChangeNoSkip(t *testing.T) {
	requireStrace(t)
	root := copyFixture(t, "go")
	cfg := filepath.Join(root, "skiptrace.json")
	ctx := context.Background()
	_, _ = engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "record"})
	p := filepath.Join(root, "pkg", "a.go")
	b, _ := os.ReadFile(p)
	_ = os.WriteFile(p, append(b, '\n'), 0644)
	res, err := engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: root, Observer: "strace", Mode: "run"})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Items {
		if it.Skipped {
			t.Fatal("must not skip after source change")
		}
	}
}

func TestStraceAncestorNewFileNoSkip(t *testing.T) {
	requireStrace(t)
	root := copyFixture(t, "go")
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

func TestIncompleteNeverSkipsOrStores(t *testing.T) {
	root := copyFixture(t, "go")
	cfg := filepath.Join(root, "skiptrace.json")
	ctx := context.Background()
	res, err := engine.Run(ctx, engine.Options{
		ConfigPath: cfg, RepoRoot: root, Observer: "fanotify-helper", Mode: "run",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range res.Items {
		if it.Skipped {
			t.Fatal("without a complete record, incomplete helper must not skip")
		}
	}
	rec, err := engine.Run(ctx, engine.Options{
		ConfigPath: cfg, RepoRoot: root, Observer: "fanotify-helper", Mode: "record",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range rec.Items {
		if it.Recorded {
			t.Fatal("incomplete observation must not store record")
		}
	}
	_ = res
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