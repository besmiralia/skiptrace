package python

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/besmiralia/skiptrace/internal/cmdsplit"
	"github.com/besmiralia/skiptrace/internal/config"
)

var defaultPythonFiles = []string{"test_*.py", "*_test.py"}

// defaultNoRecurse is pytest's norecursedirs set used by this package.
var defaultNoRecurse = []string{
	".*", "build", "dist", "CVS", "_darcs", "{arch}", "*.egg", "venv", "node_modules",
}

const (
	shortBool  = "qvsxl"
	shortValue = "kmpocrnW"
)

type optKind int

const (
	optBool optKind = iota + 1
	optValue
)

// pytestLong is the long options this package can keep on a split command.
// A name missing from this map and from pytestBlock refuses the split, unless
// it is written as --name=value (the value is attached, so it cannot be a path).
var pytestLong = map[string]optKind{
	"quiet":                         optBool,
	"verbose":                       optBool,
	"no-header":                     optBool,
	"no-summary":                    optBool,
	"disable-warnings":              optBool,
	"exitfirst":                     optBool,
	"showlocals":                    optBool,
	"full-trace":                    optBool,
	"cache-clear":                   optBool,
	"noconftest":                    optBool,
	"keep-duplicates":               optBool,
	"collect-in-virtualenv":         optBool,
	"strict-markers":                optBool,
	"strict-config":                 optBool,
	"continue-on-collection-errors": optBool,
	"pdb":                           optBool,
	"trace":                         optBool,
	"debug":                         optBool,
	"setup-only":                    optBool,
	"setup-show":                    optBool,
	"setup-plan":                    optBool,
	"stepwise-skip":                 optBool,
	"sw-skip":                       optBool,
	"doctest-ignore-import-errors":  optBool,

	"tb":                      optValue,
	"show-capture":            optValue,
	"capture":                 optValue,
	"color":                   optValue,
	"code-highlight":          optValue,
	"pastebin":                optValue,
	"maxfail":                 optValue,
	"durations":               optValue,
	"assert":                  optValue,
	"import-mode":             optValue,
	"confcutdir":              optValue,
	"rootdir":                 optValue,
	"basetemp":                optValue,
	"log-level":               optValue,
	"log-format":              optValue,
	"log-date-format":         optValue,
	"log-cli-level":           optValue,
	"log-cli-format":          optValue,
	"log-cli-date-format":     optValue,
	"log-file-level":          optValue,
	"log-file-format":         optValue,
	"log-file-date-format":    optValue,
	"log-auto-indent":         optValue,
	"pythonwarnings":          optValue,
	"ignore":                  optValue,
	"ignore-glob":             optValue,
	"deselect":                optValue,
	"lfnf":                    optValue,
	"last-failed-no-failures": optValue,
	"pdbcls":                  optValue,
	"verbosity":               optValue,
	"strict":                  optValue,
}

// pytestBlock are options that do not run the suite, or that write one shared
// output. Splitting them would drop that behavior, so the command stays whole.
var pytestBlock = map[string]bool{
	"help":              true,
	"version":           true,
	"collect-only":      true,
	"co":                true,
	"fixtures":          true,
	"fixtures-per-test": true,
	"markers":           true,
	"cache-show":        true,
	"lf":                true,
	"last-failed":       true,
	"ff":                true,
	"failed-first":      true,
	"nf":                true,
	"new-first":         true,
	"sw":                true,
	"stepwise":          true,
	"pyargs":            true,
	"doctest-modules":   true,
	"override-ini":      true,
	"junitxml":          true,
	"junit-xml":         true,
	"log-file":          true,
	"result-log":        true,
	"cov":               true,
	"cov-report":        true,
	"cov-config":        true,
	"cov-append":        true,
	"cov-branch":        true,
	"cov-fail-under":    true,
}

type parsedArgs struct {
	flags   []string
	paths   []string
	ignores []string
	globs   []string
	block   bool
	refuse  bool
	nodeID  bool
}

type rootSpec struct {
	abs      string
	explicit bool
}

func expandPytest(ctx context.Context, repoRoot, cwd string, inv invocation) ([]string, []string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	cfg, err := findConfig(cwd, repoRoot)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		return nil, nil, err
	}
	var add parsedArgs
	if cfg.s.hasAddopts {
		// addopts are prepended by pytest itself. Paths there would be
		// collected again on top of a per-file argv, so the command stays whole.
		// Flags are not copied onto children; pytest reads the config again.
		add = parsePytestArgs(cfg.s.addopts)
		if add.block || add.refuse || add.nodeID || len(add.paths) > 0 {
			return nil, nil, errLeave
		}
	}
	cli := parsePytestArgs(inv.args)
	if cli.block || cli.refuse || cli.nodeID {
		return nil, nil, errLeave
	}
	rawIgnore := make([]string, 0, len(add.ignores)+len(cli.ignores))
	rawIgnore = append(rawIgnore, add.ignores...)
	rawIgnore = append(rawIgnore, cli.ignores...)
	ignores, err := normalizeIgnores(cwd, rawIgnore)
	if err != nil {
		return nil, nil, err
	}
	globs := make([]string, 0, len(add.globs)+len(cli.globs))
	globs = append(globs, add.globs...)
	globs = append(globs, cli.globs...)

	var roots []rootSpec
	if len(cli.paths) == 0 {
		for _, abs := range cfg.roots(cwd) {
			roots = append(roots, rootSpec{abs: abs})
		}
	} else {
		for _, p := range cli.paths {
			if p == "" {
				return nil, nil, errLeave
			}
			roots = append(roots, rootSpec{abs: absPath(cwd, p), explicit: true})
		}
	}
	files, err := collectPytest(ctx, cwd, roots, cfg.s.filePatterns(), cfg.s.dirSkips(), ignores, globs)
	if err != nil {
		return nil, nil, err
	}
	return cli.flags, files, nil
}

func parsePytestArgs(args []string) parsedArgs {
	var p parsedArgs
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			for _, rest := range args[i+1:] {
				if strings.Contains(rest, "::") {
					p.nodeID = true
				}
				p.paths = append(p.paths, rest)
			}
			return p
		}
		if strings.HasPrefix(a, "--") {
			if p.longOption(a, args, &i) {
				return p
			}
			continue
		}
		if a != "-" && strings.HasPrefix(a, "-") {
			tokens, used, ok := parseShort(a, args, i)
			if !ok {
				p.refuse = true
				return p
			}
			p.flags = append(p.flags, tokens...)
			if used {
				i++
			}
			continue
		}
		if strings.Contains(a, "::") {
			p.nodeID = true
		}
		p.paths = append(p.paths, a)
	}
	return p
}

// longOption records one --option. It reports whether parsing must stop.
func (p *parsedArgs) longOption(token string, args []string, i *int) bool {
	name, val, has := splitLong(token)
	if pytestBlock[name] {
		p.block = true
		return true
	}
	kind, known := pytestLong[name]
	if !known {
		if has {
			p.flags = append(p.flags, token)
			return false
		}
		p.refuse = true
		return true
	}
	if kind == optBool {
		p.flags = append(p.flags, token)
		return false
	}
	if !has {
		if *i+1 >= len(args) {
			p.refuse = true
			return true
		}
		*i++
		val = args[*i]
		p.flags = append(p.flags, token, val)
	} else {
		p.flags = append(p.flags, token)
	}
	if val == "" && (name == "ignore" || name == "ignore-glob") {
		p.refuse = true
		return true
	}
	switch name {
	case "ignore":
		p.ignores = append(p.ignores, val)
	case "ignore-glob":
		p.globs = append(p.globs, val)
	}
	return false
}

func splitLong(token string) (name, val string, has bool) {
	body := strings.TrimPrefix(token, "--")
	name, val, has = strings.Cut(body, "=")
	return name, val, has
}

// parseShort reads one short-option token. -qvs is three bools. -ra is -r
// with the value a. -kexpr is -k with the value expr. A value flag with
// nothing left in the token takes the next argv element.
func parseShort(token string, args []string, i int) (tokens []string, usedNext, ok bool) {
	cluster := token[1:]
	if cluster == "" {
		return nil, false, false
	}
	for n := 0; n < len(cluster); n++ {
		c := cluster[n]
		switch {
		case strings.ContainsRune(shortBool, rune(c)):
			continue
		case strings.ContainsRune(shortValue, rune(c)):
			if n+1 < len(cluster) {
				return []string{token}, false, true
			}
			if i+1 >= len(args) {
				return nil, false, false
			}
			return []string{token, args[i+1]}, true, true
		default:
			return nil, false, false
		}
	}
	return []string{token}, false, true
}

func normalizeIgnores(cwd string, raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		rel, ok := normalizeIgnore(cwd, p)
		if !ok {
			return nil, errLeave
		}
		out = append(out, rel)
	}
	return out, nil
}

func normalizeIgnore(cwd, p string) (string, bool) {
	if p == "" {
		return "", false
	}
	abs := p
	if !filepath.IsAbs(p) {
		abs = filepath.Join(cwd, filepath.FromSlash(p))
	}
	rel, err := filepath.Rel(cwd, filepath.Clean(abs))
	if err != nil || cmdsplit.Escapes(rel) {
		return "", false
	}
	return filepath.ToSlash(rel), true
}

func collectPytest(ctx context.Context, cwd string, roots []rootSpec, patterns, skips, ignores, globs []string) ([]string, error) {
	var files []string
	seen := map[string]struct{}{}
	add := func(rel string) {
		if _, ok := seen[rel]; ok {
			return
		}
		seen[rel] = struct{}{}
		files = append(files, rel)
	}
	for _, root := range roots {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Stat(root.abs)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if os.IsNotExist(err) {
				return nil, errLeave
			}
			return nil, err
		}
		rel, err := slashRel(cwd, root.abs)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			if !info.Mode().IsRegular() {
				return nil, errLeave
			}
			if prefixIgnored(rel, ignores) || globIgnored(rel, globs) {
				continue
			}
			if root.explicit || matchBase(patterns, filepath.Base(root.abs)) {
				add(rel)
			}
			continue
		}
		if prefixIgnored(rel, ignores) {
			continue
		}
		found, err := walkTree(ctx, cwd, root.abs,
			func(name, childRel string) bool {
				if skipPytestDir(name, skips) {
					return false
				}
				return !prefixIgnored(childRel, ignores)
			},
			func(name, childRel string) bool {
				if prefixIgnored(childRel, ignores) || globIgnored(childRel, globs) {
					return false
				}
				return matchBase(patterns, name)
			},
		)
		if err != nil {
			return nil, err
		}
		for _, f := range found {
			add(f)
		}
	}
	return files, nil
}

func matchBase(patterns []string, name string) bool {
	for _, p := range patterns {
		ok, err := filepath.Match(p, name)
		if err == nil && ok {
			return true
		}
	}
	return false
}

func skipPytestDir(name string, patterns []string) bool {
	if name == "__pycache__" {
		return true
	}
	for _, p := range patterns {
		ok, err := filepath.Match(p, name)
		if err == nil && ok {
			return true
		}
	}
	return false
}

func prefixIgnored(rel string, ignores []string) bool {
	for _, ig := range ignores {
		if ig == "." || rel == ig || strings.HasPrefix(rel, ig+"/") {
			return true
		}
	}
	return false
}

func globIgnored(rel string, globs []string) bool {
	base := path.Base(rel)
	for _, g := range globs {
		if config.MatchGlob(g, rel) {
			return true
		}
		if strings.Contains(g, "/") {
			continue
		}
		ok, err := filepath.Match(g, base)
		if err == nil && ok {
			return true
		}
	}
	return false
}
