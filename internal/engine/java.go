package engine

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/hash"
	"github.com/besmiralia/skiptrace/internal/java/agent"
	"github.com/besmiralia/skiptrace/internal/java/select"
	"github.com/besmiralia/skiptrace/internal/model"
	"github.com/besmiralia/skiptrace/internal/plan"
	"github.com/besmiralia/skiptrace/internal/record"
)

// javaChoice is how one command is started after Maven test selection.
// A zero choice means the command runs the way plan left it.
type javaChoice struct {
	useAgent bool
	jar      string
	argv     []string // rewritten argv; nil means the tests-file argv
	ran      int
	total    int
	filtered bool // a non-empty subset is executed
	skipped  bool // nothing changed; the command is not started
}

// applyJavaSelection decides per-test filtering for Maven test commands.
// record mode always keeps the original argv. A missing javac or jar, or any
// other agent build failure, leaves every command on today's plan decision.
func applyJavaSelection(opts Options, plans []*plan.Item, commands []model.Command, repoRoot string, cfg *config.Config) ([]javaChoice, error) {
	choices := make([]javaChoice, len(commands))
	needAgent := false
	for i, cmd := range commands {
		if plans[i].Reason == "always_skip" {
			continue
		}
		if isMavenTestCommand(cmd.Argv) {
			needAgent = true
			break
		}
	}
	if !needAgent {
		return choices, nil
	}
	jar, err := agent.EnsureAgent(filepath.Join(repoRoot, ".skiptrace", "agent"))
	if err != nil {
		// No agent, no selection. The command runs as it did before this feature.
		return choices, nil
	}
	for i, cmd := range commands {
		if plans[i].Reason == "always_skip" || !isMavenTestCommand(cmd.Argv) {
			continue
		}
		choices[i].useAgent = true
		choices[i].jar = jar
		if opts.Mode == "record" {
			continue
		}
		item := plans[i]
		// Forced runs (flaky, overhead, a missing observer) keep the original argv.
		if item.Reason != "matched" || item.Record == nil || len(item.Record.JavaTests) == 0 {
			continue
		}
		mismatch, err := record.FirstMismatch(repoRoot, cfg, item.Record.Inputs)
		if err != nil {
			return nil, err
		}
		if mismatch != nil {
			item.Decision = plan.DecisionRun
			item.Reason = "inputs_changed"
			item.Mismatch = mismatch
			continue
		}
		deps, err := decodeJavaTests(item.Record.JavaTests)
		if err != nil {
			// The source inputs were omitted. Running the original command is
			// safer than skipping when the deps cannot be read.
			item.Decision = plan.DecisionRun
			item.Reason = "inputs_changed"
			continue
		}
		if len(deps) == 0 {
			continue
		}
		dec := javaselect.Decide(repoRoot, deps, fileNow(repoRoot))
		total := len(deps)
		if dec.All {
			item.Decision = plan.DecisionRun
			continue
		}
		if len(dec.Tests) == 0 {
			item.Decision = plan.DecisionSkip
			item.Reason = "tests_matched"
			choices[i].skipped = true
			choices[i].total = total
			continue
		}
		rewritten, ok := javaselect.RewriteMaven(cmd.Argv, dec.Tests)
		if !ok {
			item.Decision = plan.DecisionRun
			continue
		}
		item.Decision = plan.DecisionRun
		item.Reason = "tests_selected"
		choices[i].filtered = true
		choices[i].argv = rewritten
		choices[i].ran = len(dec.Tests)
		choices[i].total = total
	}
	return choices, nil
}

// applyRecordedJavaTests stores per-test deps on rec when the trace can be sliced.
// The record's command key is already the original argv. A rewritten run keeps
// tests that did not execute: their deps stay, and hashes are refreshed from
// the tree so the next run does not select the same tests again. It also keeps
// command inputs the rewritten run did not open, such as a jar only a skipped
// test loaded.
//
// It returns false when a rewritten run cannot be stored safely. The caller
// then leaves the previous record in place. A full run still returns true:
// its trace is the whole command, with or without per-test deps.
func applyRecordedJavaTests(rec *model.Record, repoRoot string, events []model.Event, executed, original []string, prev *model.Record) bool {
	filtered := !argvEqual(executed, original)
	deps, failClosed := javaselect.Slice(repoRoot, events)
	if failClosed || len(deps) == 0 {
		return !filtered
	}
	stored := deps
	if filtered {
		if prev == nil || len(prev.JavaTests) == 0 {
			return false
		}
		prevDeps, err := decodeJavaTests(prev.JavaTests)
		if err != nil || len(prevDeps) == 0 {
			return false
		}
		for id, d := range deps {
			prevDeps[id] = d
		}
		stored = prevDeps
	}
	if err := javaselect.AttachSources(repoRoot, stored); err != nil {
		return !filtered
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return !filtered
	}
	rec.JavaTests = raw
	inputs := rec.Inputs
	if filtered {
		inputs = mergeInputs(prev.Inputs, rec.Inputs)
	}
	rec.Inputs = dropPerTestSources(inputs, stored)
	return true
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

func decodeJavaTests(raw json.RawMessage) (map[javaselect.TestID]javaselect.Deps, error) {
	var deps map[javaselect.TestID]javaselect.Deps
	if err := json.Unmarshal(raw, &deps); err != nil {
		return nil, err
	}
	return deps, nil
}

// fileNow returns the sha256 hex of a repo-relative file. A missing file is an error.
// Decide selects every test that lists a file when now returns an error.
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

// withJavaAgent prepends the agent to JAVA_TOOL_OPTIONS on a child environment.
// It does not change the process environment. Plan already hashed that.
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
