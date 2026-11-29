//go:build skiptrace_fake

package observe

import (
	"path/filepath"

	"github.com/besmiralia/skiptrace/internal/model"
)

func WalkRepoOpen(repoRoot, rel string) model.Event {
	return model.Event{Kind: "open", Path: filepath.Join(repoRoot, rel)}
}
