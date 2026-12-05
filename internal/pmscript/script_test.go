package pmscript

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/besmiralia/skiptrace/internal/model"
)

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
