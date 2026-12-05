// Package pmscript reads one package's test script.
//
// It recognizes npm, pnpm, and yarn invocations that run the test script of
// the package in the command's working directory. Workspace fanout and a
// script that contains a shell operator are left for the caller to run whole.
package pmscript

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/besmiralia/skiptrace/internal/model"
)

// FindBin looks for node_modules/.bin/name starting at dir and walking up to
// repoRoot. pnpm hoists the binary to the workspace root, so the package
// directory often has no copy of its own.
func FindBin(repoRoot, dir, name string) (string, bool) {
	dir = filepath.Clean(dir)
	root := filepath.Clean(repoRoot)
	rel, err := filepath.Rel(root, dir)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", false
	}
	for {
		bin := filepath.Join(dir, "node_modules", ".bin", name)
		st, err := os.Stat(bin)
		if err == nil && st.Mode().IsRegular() {
			return bin, true
		}
		if dir == root {
			return "", false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// TestWords returns the words of scripts.test when argv runs that script in
// one package and the script is a single command. ok is false for workspace
// fanout, extra arguments, a missing package.json, or a shell operator.
func TestWords(repoRoot string, cmd model.Command) (words []string, ok bool) {
	if !singlePackageTest(cmd.Argv) {
		return nil, false
	}
	dir := repoRoot
	if cmd.Cwd != "" && cmd.Cwd != "." {
		dir = filepath.Join(repoRoot, filepath.FromSlash(cmd.Cwd))
	}
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, false
	}
	var pkg struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(b, &pkg) != nil {
		return nil, false
	}
	script := pkg.Scripts["test"]
	if script == "" {
		return nil, false
	}
	return shellWords(script)
}

func singlePackageTest(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	base := baseName(argv[0])
	base = strings.TrimSuffix(base, ".cmd")
	switch base {
	case "npm", "pnpm", "yarn":
	default:
		return false
	}
	var pos []string
	for _, a := range argv[1:] {
		if a == "--" || a == "-" {
			return false
		}
		if strings.HasPrefix(a, "-") {
			if !silentFlag(a) {
				return false
			}
			continue
		}
		pos = append(pos, a)
	}
	switch {
	case len(pos) == 1 && pos[0] == "test":
		return true
	case len(pos) == 1 && pos[0] == "t" && base == "npm":
		return true
	case len(pos) == 2 && pos[0] == "run" && pos[1] == "test":
		return true
	default:
		return false
	}
}

func silentFlag(a string) bool {
	switch a {
	case "-s", "--silent", "-q", "--quiet":
		return true
	}
	name, val, ok := strings.Cut(strings.TrimPrefix(a, "--"), "=")
	if !ok || (name != "silent" && name != "quiet") {
		if strings.HasPrefix(a, "-s=") || strings.HasPrefix(a, "-q=") {
			_, val, _ = strings.Cut(a, "=")
			return val == "" || val == "true" || val == "false"
		}
		return false
	}
	return val == "true" || val == "false"
}

func baseName(path string) string {
	i := strings.LastIndexAny(path, `/\`)
	if i >= 0 {
		return path[i+1:]
	}
	return path
}

// shellWords splits a package.json script into words.
// A script that contains a shell operator is not a single command.
func shellWords(s string) ([]string, bool) {
	if strings.ContainsAny(s, "$`|&;<>\n") {
		return nil, false
	}
	var words []string
	var b strings.Builder
	inWord := false
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == quote {
				quote = 0
				continue
			}
			b.WriteByte(c)
			inWord = true
			continue
		}
		switch c {
		case '\'', '"':
			quote = c
			inWord = true
		case '\\':
			if i+1 >= len(s) {
				return nil, false
			}
			i++
			b.WriteByte(s[i])
			inWord = true
		case ' ', '\t', '\r':
			if inWord {
				words = append(words, b.String())
				b.Reset()
				inWord = false
			}
		default:
			b.WriteByte(c)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	if inWord {
		words = append(words, b.String())
	}
	return words, true
}
