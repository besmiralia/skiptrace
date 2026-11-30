// Package cmdsplit is the shared naming rule for test-command expansion.
// Language strategies decide which units exist. They do not each invent a
// command name. The factory in internal/expand is the only place that chooses
// a strategy and the only place that applies always_run and always_skip to a
// parent command.
package cmdsplit

import (
	"os"
	"sort"
	"strings"

	"github.com/besmiralia/skiptrace/internal/model"
)

// ChildName is the expanded command name: the parent name plus the unit's
// path relative to the command working directory, using forward slashes.
// An empty relative path keeps the parent name.
func ChildName(parent, rel string) string {
	rel = strings.TrimPrefix(rel, "./")
	if rel == "." || rel == "" {
		return parent
	}
	if parent == rel || strings.HasSuffix(parent, "/"+rel) {
		return parent
	}
	if parent == "" {
		return rel
	}
	return parent + "/" + rel
}

// Escapes reports whether a relative path leaves the working directory.
// An expanded command whose unit is outside that directory is not produced.
func Escapes(rel string) bool {
	return rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) || strings.HasPrefix(rel, "../")
}

// Sort orders expanded commands by name, then by argv. Call it before returning
// from Expand so the plan does not depend on filesystem order.
func Sort(cmds []model.Command) {
	sort.Slice(cmds, func(i, j int) bool {
		if cmds[i].Name != cmds[j].Name {
			return cmds[i].Name < cmds[j].Name
		}
		return strings.Join(cmds[i].Argv, "\x00") < strings.Join(cmds[j].Argv, "\x00")
	})
}
