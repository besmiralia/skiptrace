package envkey

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/besmiralia/skiptrace/internal/config"
)

// Builtin CI volatile denylist (closed decision #6).
var builtinDenylist = map[string]bool{
	"GITHUB_RUN_ID": true, "GITHUB_RUN_NUMBER": true, "GITHUB_RUN_ATTEMPT": true,
	"GITHUB_JOB": true, "GITHUB_SHA": true, "GITHUB_REF": true, "GITHUB_REF_NAME": true,
	"GITHUB_REF_PROTECTED": true, "GITHUB_REF_TYPE": true, "GITHUB_HEAD_REF": true, "GITHUB_BASE_REF": true,
	"GITHUB_EVENT_NAME": true, "GITHUB_EVENT_PATH": true, "GITHUB_OUTPUT": true,
	"GITHUB_ENV": true, "GITHUB_PATH": true, "GITHUB_STEP_SUMMARY": true, "GITHUB_STATE": true,
	"GITHUB_ARTIFACTS": true, "GITHUB_ARTIFACTS_LIST": true,
	"GITHUB_TOKEN": true, "GITHUB_ACTION": true, "GITHUB_ACTION_REF": true,
	"GITHUB_ACTION_REPOSITORY": true, "GITHUB_ACTION_PATH": true, "GITHUB_ACTOR": true,
	"GITHUB_ACTOR_ID": true, "GITHUB_TRIGGERING_ACTOR": true, "GITHUB_WORKFLOW": true,
	"GITHUB_WORKFLOW_REF": true, "GITHUB_WORKFLOW_SHA": true, "GITHUB_RETENTION_DAYS": true,
	"ACTIONS_RUNNER_DEBUG": true, "RUNNER_OS": true, "RUNNER_ARCH": true,
	"INVOCATION_ID": true, "JOURNAL_STREAM": true, "SSH_AUTH_SOCK": true,
	"HOSTNAME": true, "PWD": true, "OLDPWD": true, "SHLVL": true, "_": true,
	"TERM": true, "TERM_PROGRAM": true, "COLORTERM": true, "DISPLAY": true,
	"SKIPTRACE_STORE": true,
}

func envExcluded(name string, extra []string) bool {
	if builtinDenylist[name] {
		return true
	}
	// ACTIONS_* and RUNNER_* change every job (runner name, tracking id, cache token).
	// SKIPTRACE_* is this tool's own wiring.
	if strings.HasPrefix(name, "ACTIONS_") || strings.HasPrefix(name, "RUNNER_") || strings.HasPrefix(name, "SKIPTRACE_") {
		return true
	}
	for _, p := range extra {
		if config.MatchGlob(p, name) {
			return true
		}
	}
	return false
}

func envRedacted(name string, redact []string) bool {
	upper := strings.ToUpper(name)
	for _, p := range redact {
		pat := strings.ToUpper(strings.ReplaceAll(p, "*", ""))
		if pat != "" && strings.Contains(upper, pat) {
			return true
		}
		if config.MatchGlob(p, name) {
			return true
		}
	}
	return false
}

func BuildEnvMap(hmacKey []byte, cfg *config.EnvCfg) map[string]string {
	names := make([]string, 0, len(os.Environ()))
	for _, kv := range os.Environ() {
		i := strings.IndexByte(kv, '=')
		if i < 0 {
			continue
		}
		name := kv[:i]
		if envExcluded(name, cfg.Exclude) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	out := make(map[string]string, len(names))
	for _, name := range names {
		val := os.Getenv(name)
		if envRedacted(name, cfg.Redact) {
			mac := hmac.New(sha256.New, hmacKey)
			mac.Write([]byte(name + "=" + val))
			sum := mac.Sum(nil)
			out[name] = "hmac:" + hex.EncodeToString(sum)
		} else {
			h := sha256.Sum256([]byte(name + "=" + val))
			out[name] = "sha256:" + hex.EncodeToString(h[:])
		}
	}
	return out
}

// GoAlwaysInputs documents always-recorded paths for Go (closed decision #9).
func GoAlwaysInputs(repoRoot string) []string {
	return existingRootFiles(repoRoot, "go.mod", "go.sum")
}

// JSAlwaysInputs are the root manifest and lockfiles for npm, pnpm, and Yarn.
// A change reruns every command, including one that never opens the lockfile.
// Yarn Classic and Yarn Berry both use yarn.lock.
func JSAlwaysInputs(repoRoot string) []string {
	return existingRootFiles(repoRoot, "package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock")
}

func existingRootFiles(repoRoot string, rels ...string) []string {
	var paths []string
	for _, rel := range rels {
		p := filepath.Join(repoRoot, rel)
		if _, err := os.Stat(p); err == nil {
			paths = append(paths, p)
		}
	}
	return paths
}
