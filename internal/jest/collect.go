package jest

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/besmiralia/skiptrace/internal/strategy"
)

// Collect reads every JSON file in the report directory.
//
// Workers each write w-<pid>.json. Paths for one test file are unioned:
// dropping a path would let a later run skip a file that read it. A path
// under node_modules is copied onto every test file. A worker loads a
// dependency once and the next file in that process may not require it
// again; leaving it on only the first file would be a wrong skip.
// jest-results.json, when present, is Jest's own --json output and supplies
// pass/fail. A status this package does not know leaves StatusKnown false
// so the engine uses the process exit code. A file Jest skipped or only
// partly ran is stored as not passed: StatusKnown false plus a zero exit
// would record a pass.
func (selector) Collect(reportPath string) (map[string]strategy.FileFacts, bool) {
	entries, err := os.ReadDir(reportPath)
	if err != nil {
		return nil, false
	}
	paths := map[string]map[string]struct{}{}
	status := map[string]statusKind{}
	var cwds []string
	var results []jestFileResult
	saw := false
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(reportPath, entry.Name()))
		if err != nil {
			return nil, false
		}
		kind, err := classify(body)
		if err != nil {
			return nil, false
		}
		switch kind.kind {
		case kindWorker:
			saw = true
			if kind.cwd != "" {
				cwds = append(cwds, kind.cwd)
			}
			for file, list := range kind.files {
				addPaths(paths, file, list)
			}
		case kindJest:
			saw = true
			results = append(results, kind.results...)
		default:
			return nil, false
		}
	}
	if !saw {
		return nil, false
	}
	// Jest's result file has absolute paths. Worker files carry the cwd that
	// those paths were resolved against, so status is applied after every
	// worker file has been read.
	for _, tr := range results {
		name := tr.Name
		if name == "" {
			name = tr.TestFilePath
		}
		key := relKey(cwds, name)
		if key == "" {
			continue
		}
		status[key] = mergeStatus(status[key], tr.Status)
	}
	// Status lines may name a file the hook did not see. Keep the key so a
	// failure is not overwritten by the process exit code.
	for key := range status {
		if _, ok := paths[key]; !ok {
			paths[key] = map[string]struct{}{}
		}
	}
	spreadNodeModules(paths)
	out := make(map[string]strategy.FileFacts, len(paths))
	for file, set := range paths {
		facts := strategy.FileFacts{Paths: setKeys(set)}
		switch status[file] {
		case statusPassed:
			facts.Passed = true
			facts.StatusKnown = true
		case statusFailed, statusPartial:
			facts.Passed = false
			facts.StatusKnown = true
		}
		out[file] = facts
	}
	return out, true
}

type reportKind int

const (
	kindUnknown reportKind = iota
	kindWorker
	kindJest
)

type classified struct {
	kind    reportKind
	cwd     string
	files   map[string][]string
	results []jestFileResult
}

type jestFileResult struct {
	Name         string `json:"name"`
	TestFilePath string `json:"testFilePath"`
	Status       string `json:"status"`
}

func classify(body []byte) (classified, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return classified{}, err
	}
	if results, ok := raw["testResults"]; ok && len(bytes.TrimSpace(results)) > 0 && bytes.TrimSpace(results)[0] == '[' {
		var parsed struct {
			TestResults []jestFileResult `json:"testResults"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return classified{}, err
		}
		return classified{kind: kindJest, results: parsed.TestResults}, nil
	}
	v, hasV := raw["v"]
	_, hasFiles := raw["files"]
	if hasV && hasFiles {
		var n int
		if json.Unmarshal(v, &n) != nil || n != 1 {
			return classified{}, errNotList
		}
		var parsed struct {
			Cwd   string              `json:"cwd"`
			Files map[string][]string `json:"files"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil || parsed.Files == nil {
			return classified{}, errNotList
		}
		return classified{kind: kindWorker, cwd: parsed.Cwd, files: parsed.Files}, nil
	}
	return classified{}, errNotList
}

type statusKind int

const (
	statusMissing statusKind = iota
	statusPassed
	statusFailed
	statusPartial
)

func mergeStatus(cur statusKind, s string) statusKind {
	switch s {
	case "passed":
		if cur == statusFailed || cur == statusPartial {
			return cur
		}
		return statusPassed
	case "failed":
		return statusFailed
	case "skipped", "focused":
		if cur == statusFailed {
			return statusFailed
		}
		return statusPartial
	default:
		return cur
	}
}

func addPaths(dst map[string]map[string]struct{}, file string, list []string) {
	file = filepath.ToSlash(file)
	if file == "" || strings.HasPrefix(file, "../") || file == ".." {
		return
	}
	set := dst[file]
	if set == nil {
		set = map[string]struct{}{}
		dst[file] = set
	}
	for _, p := range list {
		p = filepath.ToSlash(p)
		if p == "" || p == ".." || strings.HasPrefix(p, "../") {
			continue
		}
		set[p] = struct{}{}
	}
}

func spreadNodeModules(files map[string]map[string]struct{}) {
	shared := map[string]struct{}{}
	for _, set := range files {
		for p := range set {
			if isNodeModules(p) {
				shared[p] = struct{}{}
			}
		}
	}
	if len(shared) == 0 {
		return
	}
	for _, set := range files {
		for p := range shared {
			set[p] = struct{}{}
		}
	}
}

func isNodeModules(p string) bool {
	return p == "node_modules" || strings.HasPrefix(p, "node_modules/") || strings.Contains(p, "/node_modules/")
}

func relKey(cwds []string, abs string) string {
	if abs == "" {
		return ""
	}
	abs = filepath.Clean(abs)
	var best string
	for _, cwd := range cwds {
		if cwd == "" {
			continue
		}
		rel, err := filepath.Rel(filepath.Clean(cwd), abs)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
			continue
		}
		if len(rel) > len(best) {
			best = rel
		}
	}
	return best
}

func setKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for p := range set {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
