package javaselect

import (
	"path/filepath"
	"sort"
	"strings"
)

// mavenValueFlags consume the next argv when the value is not joined with '='.
var mavenValueFlags = map[string]bool{
	"-f": true, "--file": true,
	"-s": true, "--settings": true,
	"-gs": true, "--global-settings": true,
	"-t": true, "--toolchains": true,
	"-gt": true, "--global-toolchains": true,
	"-D": true, "--define": true,
	"-P": true, "--activate-profiles": true,
	"-pl": true, "--projects": true,
	"-rf": true, "--resume-from": true,
	"-T": true, "--threads": true,
	"-b": true, "--builder": true,
	"-l": true, "--log-file": true,
	"--color":                   true,
	"--encrypt-master-password": true,
	"--encrypt-password":        true,
}

// mavenBoolFlags are switches that do not consume the next argv.
var mavenBoolFlags = map[string]bool{
	"-am": true, "--also-make": true,
	"-amd": true, "--also-make-dependents": true,
	"-B": true, "--batch-mode": true,
	"-C": true, "--strict-checksums": true,
	"-c": true, "--lax-checksums": true,
	"-e": true, "--errors": true,
	"-fae": true, "--fail-at-end": true,
	"-ff": true, "--fail-fast": true,
	"-fn": true, "--fail-never": true,
	"-h": true, "--help": true,
	"-N": true, "--non-recursive": true,
	"-npr": true, "--no-plugin-registry": true,
	"-npu": true, "--no-plugin-updates": true,
	"-cpu": true, "--check-plugin-updates": true,
	"-nsu": true, "--no-snapshot-updates": true,
	"-o": true, "--offline": true,
	"-q": true, "--quiet": true,
	"-U": true, "--update-snapshots": true,
	"-up": true, "--update-plugins": true,
	"-v": true, "--version": true,
	"-V": true, "--show-version": true,
	"-X": true, "--debug": true,
	"-ntp": true, "--no-transfer-progress": true,
}

// RewriteMaven inserts -Dtest=... immediately before the test goal.
// It returns false when argv is not a Maven test command, when -Dtest or
// -Dfailsafe is already present, or when a flag is not recognized (the caller
// then runs the original argv).
//
// Surefire receives Class#method. Methods of one class are joined with '+',
// classes with ','. A TestID with an empty Method emits the class name only,
// which runs every method of that class. Names are sorted so the flag is stable.
func RewriteMaven(argv []string, tests []TestID) ([]string, bool) {
	if len(argv) == 0 || len(tests) == 0 || !mavenBin(argv[0]) {
		return nil, false
	}
	if hasSelectionProperty(argv) {
		return nil, false
	}
	goal, ok := mavenTestGoal(argv)
	if !ok {
		return nil, false
	}
	spec := formatDTest(tests)
	if spec == "" {
		return nil, false
	}
	out := make([]string, 0, len(argv)+1)
	out = append(out, argv[:goal]...)
	out = append(out, "-Dtest="+spec)
	out = append(out, argv[goal:]...)
	return out, true
}

func mavenBin(argv0 string) bool {
	b := strings.ToLower(filepath.Base(argv0))
	b = strings.TrimSuffix(b, ".exe")
	b = strings.TrimSuffix(b, ".cmd")
	b = strings.TrimSuffix(b, ".bat")
	switch b {
	case "mvn", "mvnw", "maven":
		return true
	default:
		return false
	}
}

func hasSelectionProperty(argv []string) bool {
	for _, a := range argv {
		if a == "-Dtest" || strings.HasPrefix(a, "-Dtest=") {
			return true
		}
		if a == "-Dfailsafe" || strings.HasPrefix(a, "-Dfailsafe") {
			return true
		}
	}
	return false
}

// mavenTestGoal returns the index of the test goal. Unknown flags refuse the
// rewrite so a value is not mistaken for the goal.
func mavenTestGoal(argv []string) (int, bool) {
	goal := -1
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		if a == "" {
			return 0, false
		}
		if !strings.HasPrefix(a, "-") {
			if isTestGoal(a) && goal < 0 {
				goal = i
			}
			continue
		}
		name, inline, hasInline := strings.Cut(a, "=")
		if hasInline {
			// -Dkey=value, --file=pom.xml, -pl=mod. A bare -Dtest= is already
			// rejected. Other inline values do not consume the next argv.
			if name == "-D" || name == "--define" || strings.HasPrefix(a, "-D") || strings.HasPrefix(a, "--") || mavenValueFlags[name] || mavenBoolFlags[name] {
				continue
			}
			return 0, false
		}
		if strings.HasPrefix(a, "-D") && a != "-D" && a != "--define" {
			continue
		}
		if strings.HasPrefix(a, "-P") && a != "-P" && a != "--activate-profiles" {
			continue
		}
		if mavenBoolFlags[a] {
			continue
		}
		if mavenValueFlags[a] {
			if i+1 >= len(argv) {
				return 0, false
			}
			i++
			continue
		}
		_ = inline
		return 0, false
	}
	if goal < 0 {
		return 0, false
	}
	return goal, true
}

func isTestGoal(a string) bool {
	if a == "test" {
		return true
	}
	// surefire:test, but not test-compile and not an argument that merely
	// contains the letters.
	return strings.HasSuffix(a, ":test") && !strings.Contains(a, "=")
}

// formatDTest renders the Surefire -Dtest value.
// An empty Method means every recorded method of that class is selected, so
// the class name is emitted alone.
func formatDTest(tests []TestID) string {
	type group struct {
		methods []string
		all     bool
	}
	byClass := map[string]*group{}
	var classes []string
	for _, t := range tests {
		if t.Class == "" {
			continue
		}
		g := byClass[t.Class]
		if g == nil {
			g = &group{}
			byClass[t.Class] = g
			classes = append(classes, t.Class)
		}
		if t.Method == "" {
			g.all = true
			continue
		}
		g.methods = append(g.methods, t.Method)
	}
	if len(classes) == 0 {
		return ""
	}
	sort.Strings(classes)
	parts := make([]string, 0, len(classes))
	for _, class := range classes {
		g := byClass[class]
		if g.all {
			parts = append(parts, class)
			continue
		}
		methods := uniqueSorted(g.methods)
		if len(methods) == 0 {
			continue
		}
		parts = append(parts, class+"#"+strings.Join(methods, "+"))
	}
	return strings.Join(parts, ",")
}

func uniqueSorted(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	for _, s := range in {
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
