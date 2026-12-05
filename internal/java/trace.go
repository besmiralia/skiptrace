package java

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/besmiralia/skiptrace/internal/hash"
	"github.com/besmiralia/skiptrace/internal/java/agent"
	"github.com/besmiralia/skiptrace/internal/java/select"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/strategy"
)

// The Java strategy owns Maven test selection. Gradle stays on Expand.
var _ strategy.TraceSelector = javaStrategy{}

// Owns reports whether argv is a Maven test or surefire:test command.
// Gradle test commands are expanded by project and are not selected here.
func (javaStrategy) Owns(repoRoot string, cmd model.Command) bool {
	return isMavenTestCommand(cmd.Argv)
}

// Prepare installs the agent on the child environment. When the command
// inputs still match, a private or static method change rewrites argv to the
// tests that name that method. Anything ambiguous runs the original argv.
// A missing javac or jar leaves the command as plan decided it.
func (javaStrategy) Prepare(ctx context.Context, in strategy.PrepareInput) (strategy.PreparedRun, error) {
	if err := ctx.Err(); err != nil {
		return strategy.PreparedRun{}, err
	}
	if !isMavenTestCommand(in.Cmd.Argv) {
		return strategy.PreparedRun{}, nil
	}
	jar, err := agent.EnsureAgent(filepath.Join(in.RepoRoot, ".skiptrace", "agent"))
	if err != nil {
		return strategy.PreparedRun{}, nil
	}
	env := withJavaAgent(in.Environ, jar, filepath.Join(in.RepoRoot, ".skiptrace", "probe"))
	out := strategy.PreparedRun{Env: env}
	if !in.Narrow || in.Prev == nil || len(in.Prev.JavaTests) == 0 {
		return out, nil
	}
	deps, err := decodeJavaTests(in.Prev.JavaTests)
	if err != nil {
		out.Run = true
		out.Reason = "inputs_changed"
		return out, nil
	}
	if len(deps) == 0 {
		return out, nil
	}
	dec := javaselect.Decide(in.RepoRoot, deps, fileNow(in.RepoRoot))
	total := len(deps)
	if dec.All {
		out.Run = true
		return out, nil
	}
	if len(dec.Tests) == 0 {
		return strategy.PreparedRun{
			Skip:       true,
			Reason:     "tests_matched",
			TestsTotal: total,
		}, nil
	}
	rewritten, ok := javaselect.RewriteMaven(in.Cmd.Argv, dec.Tests)
	if !ok {
		out.Run = true
		return out, nil
	}
	out.Run = true
	out.Reason = "tests_selected"
	out.Argv = rewritten
	out.TestsRan = len(dec.Tests)
	out.TestsTotal = total
	return out, nil
}

// Finish stores per-test dependencies on rec. A rewritten run keeps tests
// that did not execute and refreshes their hashes, and it keeps command
// inputs this run did not open. It returns false when that rewritten trace
// cannot be stored safely.
func (javaStrategy) Finish(in strategy.FinishInput) bool {
	if in.Rec == nil {
		return argvEqual(in.Executed, in.Original)
	}
	filtered := !argvEqual(in.Executed, in.Original)
	deps, failClosed := javaselect.Slice(in.RepoRoot, in.Events)
	if failClosed || len(deps) == 0 {
		return !filtered
	}
	stored := deps
	if filtered {
		if in.Prev == nil || len(in.Prev.JavaTests) == 0 {
			return false
		}
		prevDeps, err := decodeJavaTests(in.Prev.JavaTests)
		if err != nil || len(prevDeps) == 0 {
			return false
		}
		for id, d := range deps {
			prevDeps[id] = d
		}
		stored = prevDeps
	}
	if err := javaselect.AttachSources(in.RepoRoot, stored); err != nil {
		return !filtered
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return !filtered
	}
	in.Rec.JavaTests = raw
	inputs := in.Rec.Inputs
	if filtered && in.Prev != nil {
		inputs = mergeInputs(in.Prev.Inputs, in.Rec.Inputs)
	}
	in.Rec.Inputs = dropPerTestSources(inputs, stored)
	return true
}

func decodeJavaTests(raw json.RawMessage) (map[javaselect.TestID]javaselect.Deps, error) {
	var deps map[javaselect.TestID]javaselect.Deps
	if err := json.Unmarshal(raw, &deps); err != nil {
		return nil, err
	}
	return deps, nil
}

func fileNow(repoRoot string) func(rel string) (string, error) {
	return func(rel string) (string, error) {
		abs := filepath.Join(repoRoot, filepath.FromSlash(rel))
		v, _, err := hash.FileContent(abs)
		if err != nil {
			return "", err
		}
		hex, ok := strings.CutPrefix(v, "sha256:")
		if !ok || hex == "" || hex == "absent" {
			return "", fmt.Errorf("missing file %s", rel)
		}
		return hex, nil
	}
}

func isMavenTestCommand(argv []string) bool {
	if len(argv) < 2 || !mavenProgram(argv[0]) {
		return false
	}
	for _, a := range argv[1:] {
		if a == "test" || a == "surefire:test" {
			return true
		}
	}
	return false
}

func mavenProgram(argv0 string) bool {
	b := strings.ToLower(filepath.Base(argv0))
	b = strings.TrimSuffix(b, ".exe")
	b = strings.TrimSuffix(b, ".cmd")
	b = strings.TrimSuffix(b, ".bat")
	return b == "mvn" || b == "mvnw"
}

// withJavaAgent prepends the agent to JAVA_TOOL_OPTIONS. It does not change
// the process environment. Plan already hashed that.
func withJavaAgent(env []string, jar, probeDir string) []string {
	opt := agent.ToolOptions(jar, probeDir)
	out := make([]string, 0, len(env)+1)
	found := false
	for _, kv := range env {
		name, val, ok := strings.Cut(kv, "=")
		if ok && name == "JAVA_TOOL_OPTIONS" && !found {
			if val == "" {
				out = append(out, "JAVA_TOOL_OPTIONS="+opt)
			} else {
				out = append(out, "JAVA_TOOL_OPTIONS="+opt+" "+val)
			}
			found = true
			continue
		}
		out = append(out, kv)
	}
	if !found {
		out = append(out, "JAVA_TOOL_OPTIONS="+opt)
	}
	return out
}

// dropPerTestSources removes file-content inputs whose repo-relative path is a
// per-test source. Directory listings, pom files, and other always-inputs stay,
// so a source edit is not a command-level mismatch and a new file still is.
func dropPerTestSources(inputs []model.Input, deps map[javaselect.TestID]javaselect.Deps) []model.Input {
	sources := map[string]struct{}{}
	for _, d := range deps {
		for _, s := range d.Sources {
			if rel := cleanRepoRel(s); rel != "" {
				sources[rel] = struct{}{}
			}
		}
	}
	if len(sources) == 0 {
		return inputs
	}
	kept := make([]model.Input, 0, len(inputs))
	for _, in := range inputs {
		if in.Kind == "file" || in.Kind == "absent" {
			if rel, ok := inputRepoRel(in.Path); ok {
				if _, drop := sources[rel]; drop && !alwaysKeptInput(rel) {
					continue
				}
			}
		}
		kept = append(kept, in)
	}
	return kept
}

func inputRepoRel(p string) (string, bool) {
	if !strings.HasPrefix(p, "repo:") {
		return "", false
	}
	rel := strings.TrimPrefix(p, "repo:")
	if rel == "." {
		return "", false
	}
	rel = cleanRepoRel(rel)
	if rel == "" {
		return "", false
	}
	return rel, true
}

func cleanRepoRel(p string) string {
	p = filepath.ToSlash(strings.TrimSpace(p))
	if p == "" {
		return ""
	}
	p = path.Clean(p)
	if p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return ""
	}
	return p
}

// alwaysKeptInput is a path whose file content stays a command input even when
// a test opened it. These are the Java, Go, and JavaScript always-inputs.
func alwaysKeptInput(rel string) bool {
	rel = cleanRepoRel(rel)
	if rel == "" {
		return false
	}
	base := path.Base(rel)
	switch base {
	case "pom.xml", "mvnw", "mvnw.cmd",
		"build.gradle", "build.gradle.kts",
		"settings.gradle", "settings.gradle.kts",
		"gradle.properties", "gradle.lockfile",
		"go.mod", "go.sum",
		"package.json", "package-lock.json", "pnpm-lock.yaml", "yarn.lock":
		return true
	}
	if rel == "gradle/libs.versions.toml" || strings.HasSuffix(rel, "/gradle/libs.versions.toml") {
		return true
	}
	if base == "gradle-wrapper.properties" && (rel == "gradle/wrapper/gradle-wrapper.properties" || strings.HasSuffix(rel, "/gradle/wrapper/gradle-wrapper.properties")) {
		return true
	}
	if rel == ".mvn" || strings.HasPrefix(rel, ".mvn/") || strings.Contains(rel, "/.mvn/") {
		return true
	}
	return false
}

// mergeInputs keeps every previous input and lets the new trace replace the
// same kind and path. A rewritten run does not see files that only a skipped
// test opened, and dropping those inputs would hide a later change.
func mergeInputs(prev, cur []model.Input) []model.Input {
	out := make([]model.Input, 0, len(prev)+len(cur))
	idx := map[string]int{}
	add := func(in model.Input) {
		k := in.Kind + "\x00" + in.Path
		if i, ok := idx[k]; ok {
			out[i] = in
			return
		}
		idx[k] = len(out)
		out = append(out, in)
	}
	for _, in := range prev {
		add(in)
	}
	for _, in := range cur {
		add(in)
	}
	return out
}

func argvEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
