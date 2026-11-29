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

func TestFixtureGoSkipAfterRecord(t *testing.T) {
	runFixture(t, "go")
}

func TestFixturePythonSkipAfterRecord(t *testing.T) {
	runFixture(t, "python")
}

func TestFixtureJavaSkipAfterRecord(t *testing.T) {
	runFixture(t, "java")
}

func runFixture(t *testing.T, lang string) {
	root := filepath.Join("testdata", "fixtures", lang)
	abs, _ := filepath.Abs(root)
	cfg := filepath.Join(abs, "skiptrace.yaml")

	ctx := context.Background()
	_, err := engine.Run(ctx, engine.Options{
		ConfigPath: cfg,
		RepoRoot:   abs,
		Observer:   "fake",
		Mode:       "record",
	})
	if err != nil {
		t.Fatalf("record: %v", err)
	}
	res, err := engine.Run(ctx, engine.Options{
		ConfigPath: cfg,
		RepoRoot:   abs,
		Observer:   "fake",
		Mode:       "run",
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, it := range res.Items {
		if !it.Skipped {
			t.Fatalf("expected skip for %s, got run (%s)", it.Name, it.Reason)
		}
	}
}

func TestIncompleteObserverNeverSkips(t *testing.T) {
	root := filepath.Join("testdata", "fixtures", "go")
	abs, _ := filepath.Abs(root)
	cfg := filepath.Join(abs, "skiptrace.yaml")
	ctx := context.Background()
	// record with fake
	_, _ = engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: abs, Observer: "fake", Mode: "record"})
	// fanotify-helper not installed -> probe fails -> must run even if a record matches
	res, err := engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: abs, Observer: "fanotify-helper", Mode: "run"})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	for _, it := range res.Items {
		if it.Skipped {
			t.Fatal("should not skip with incomplete fanotify-helper observation")
		}
	}
}

func TestStraceIntegration(t *testing.T) {
	if !observe.StraceIntegrationEnabled() {
		t.Skip("strace probe unavailable in this environment")
	}
	root := filepath.Join("testdata", "fixtures", "go")
	abs, _ := filepath.Abs(root)
	cfg := filepath.Join(abs, "skiptrace.yaml")
	ctx := context.Background()
	_, err := engine.Run(ctx, engine.Options{ConfigPath: cfg, RepoRoot: abs, Observer: "strace", Mode: "record"})
	if err != nil {
		t.Fatalf("strace record: %v", err)
	}
}

func TestBuiltCLI(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "skiptrace")
	out, err := exec.Command("go", "build", "-o", bin, "./cmd/skiptrace").CombinedOutput()
	if err != nil {
		t.Fatalf("build cli: %v\n%s", err, out)
	}
	if err := exec.Command(bin, "version").Run(); err != nil {
		t.Fatal(err)
	}
}

func TestMain(m *testing.M) {
	if wd, err := os.Getwd(); err == nil {
		if filepath.Base(wd) == "e2e" {
			_ = os.Chdir("..")
		}
	}
	os.Exit(m.Run())
}