package pmscript

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/besmiralia/skiptrace/internal/model"
)

func TestFindBinWalksUpToTheWorkspaceRoot(t *testing.T) {
	root := t.TempDir()
	binDir := filepath.Join(root, "node_modules", ".bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(binDir, "vitest")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	web := filepath.Join(root, "apps", "web")
	if err := os.MkdirAll(web, 0o755); err != nil {
		t.Fatal(err)
	}
	got, ok := FindBin(root, web, "vitest")
	if !ok || got != bin {
		t.Fatalf("FindBin = %q ok=%v", got, ok)
	}
	if _, ok := FindBin(root, web, "jest"); ok {
		t.Fatal("a missing binary must stay unresolved")
	}
}

func TestTestWords(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"test":"vitest run"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	words, ok := TestWords(root, model.Command{Argv: []string{"pnpm", "test"}, Cwd: "."})
	if !ok || len(words) != 2 || words[0] != "vitest" || words[1] != "run" {
		t.Fatalf("words: %v ok=%v", words, ok)
	}
	if _, ok := TestWords(root, model.Command{Argv: []string{"pnpm", "-r", "test"}, Cwd: "."}); ok {
		t.Fatal("workspace fanout must stay whole")
	}
	if err := os.WriteFile(filepath.Join(root, "package.json"), []byte(`{"scripts":{"test":"vitest run && tsc"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, ok := TestWords(root, model.Command{Argv: []string{"npm", "test"}, Cwd: "."}); ok {
		t.Fatal("shell operator must stay whole")
	}
}
