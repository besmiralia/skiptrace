// Package selectfile is the shared path accounting for one-process test
// runners. A runner reports the files each test loaded. Paths the observer
// saw and no test file claimed are inputs of every test file that ran.
package selectfile

import (
	"path/filepath"
	"sort"
	"strings"

	"github.com/besmiralia/skiptrace/internal/model"
)

// UnclaimedRepoPaths returns repository-relative paths, forward slashes,
// that events opened and claimed does not name. claimed entries are
// repository-relative or absolute paths inside the repository.
func UnclaimedRepoPaths(repoRoot string, events []model.Event, claimed []string) []string {
	have := map[string]struct{}{}
	for _, p := range claimed {
		if rel, ok := repoRel(repoRoot, p); ok {
			have[rel] = struct{}{}
		}
	}
	seen := map[string]struct{}{}
	var out []string
	for _, e := range events {
		switch e.Kind {
		case "open", "exec", "access", "dir":
		default:
			continue
		}
		rel, ok := repoRel(repoRoot, e.Path)
		if !ok {
			continue
		}
		if _, dup := have[rel]; dup {
			continue
		}
		if _, dup := seen[rel]; dup {
			continue
		}
		seen[rel] = struct{}{}
		out = append(out, rel)
	}
	sort.Strings(out)
	return out
}

// RepoRel returns p relative to repoRoot with forward slashes.
// Absolute paths outside the repository are not ok. Relative paths are
// cleaned and still rejected when they leave the repository.
func RepoRel(repoRoot, p string) (string, bool) {
	return repoRel(repoRoot, p)
}

func repoRel(repoRoot, p string) (string, bool) {
	if p == "" {
		return "", false
	}
	root := filepath.Clean(repoRoot)
	abs := p
	if !filepath.IsAbs(p) {
		abs = filepath.Join(root, filepath.FromSlash(p))
	}
	abs = filepath.Clean(abs)
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "", false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}
