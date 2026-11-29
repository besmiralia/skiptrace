package record_test

import (
	"os"
	"path/filepath"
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