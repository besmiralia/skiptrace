package selectfile

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/besmiralia/skiptrace/internal/model"
)

func TestUnclaimedRepoPaths(t *testing.T) {
	root := t.TempDir()
	claimed := filepath.Join(root, "src", "a.js")
	extra := filepath.Join(root, "fixtures", "row.json")
	outside := filepath.Join(filepath.Dir(root), "other.txt")
	events := []model.Event{
		{Kind: "open", Path: claimed},
		{Kind: "open", Path: extra},
		{Kind: "open", Path: extra},
		{Kind: "open", Path: outside},
		{Kind: "exec", Path: filepath.Join(root, "node_modules", ".bin", "vitest")},
	}
	got := UnclaimedRepoPaths(root, events, []string{"src/a.js"})
	want := []string{"fixtures/row.json", "node_modules/.bin/vitest"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v", got)
	}
}
