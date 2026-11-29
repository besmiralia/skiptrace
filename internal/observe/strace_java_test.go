//go:build skiptrace_fake

package observe

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStraceJavaFixtureComplete(t *testing.T) {
	if !StraceIntegrationEnabled() {
		t.Skip("no strace")
	}
	root := t.TempDir()
	src := filepath.Join("..", "..", "testdata", "fixtures", "java")
	filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if strings.Contains(rel, ".skiptrace") {
			return nil
		}
		out := filepath.Join(root, rel)
		os.MkdirAll(filepath.Dir(out), 0755)
		b, _ := os.ReadFile(p)
		return os.WriteFile(out, b, info.Mode())
	})
	s := NewStrace("strace")
	argv := []string{"sh", "-c", "cd src && javac App.java AppTest.java && java AppTest"}
	_, exit, _, _, complete, inc, err := s.Run(context.Background(), argv, root, os.Environ(), root)
	if err != nil || exit != 0 {
		t.Fatalf("run err=%v exit=%d", err, exit)
	}
	if !complete {
		t.Fatalf("incomplete: %v", inc)
	}
}
