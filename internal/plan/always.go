package plan

import (
	"strings"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/model"
)

func alwaysPolicy(cmd model.Command, cfg *config.Config) (run bool, skip bool, reason string) {
	name := cmd.Name
	cwd := cmd.Cwd
	if strings.HasPrefix(cwd, "./") {
		cwd = strings.TrimPrefix(cwd, "./")
	}
	ar := matchAny(cfg.AlwaysRun, name, cwd)
	as := matchAny(cfg.AlwaysSkip, name, cwd)
	if ar && as {
		return true, false, "always_run"
	}
	if ar {
		return true, false, "always_run"
	}
	if as {
		return false, true, "always_skip"
	}
	return false, false, ""
}

func matchAny(globs []string, name, cwd string) bool {
	for _, g := range globs {
		if config.MatchGlob(g, name) {
			return true
		}
		if cwd != "" && config.MatchGlob(g, cwd) {
			return true
		}
		if cwd != "" && config.MatchGlob(g, cwd+"/**") {
			return true
		}
	}
	return false
}

// Always reports whether cmd matches always_run or always_skip.
// always_run wins when both match.
func Always(cmd model.Command, cfg *config.Config) (run, skip bool) {
	run, skip, _ = alwaysPolicy(cmd, cfg)
	return run, skip
}

func applyAlways(cmd model.Command, cfg *config.Config, item *Item) {
	run, skip, reason := alwaysPolicy(cmd, cfg)
	if skip {
		item.Decision = DecisionSkip
		item.Reason = reason
		return
	}
	if run {
		item.Decision = DecisionRun
		item.Reason = reason
	}
}

// DecisionSkipNoRecord is used when always_skip (no store write).
func IsAlwaysSkip(item *Item) bool {
	return item.Reason == "always_skip"
}
