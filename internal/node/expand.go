package node

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/besmiralia/skiptrace/internal/cmdsplit"
	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/model"
)

func expandNode(ctx context.Context, repoRoot string, cmd model.Command) ([]model.Command, error) {
	base := baseName(cmd.Argv[0])
	if base != "node" && base != "nodejs" {
		return nil, errPass
	}
	parsed := parseNodeArgs(cmd.Argv[1:])
	if !parsed.sawTest || parsed.block {
		return nil, errPass
	}
	cwd := absCWD(repoRoot, cmd.Cwd)
	files, ok, err := discover(ctx, cwd, parsed.positionals, parsed.includeTS)
	if err != nil || !ok || len(files) < 2 {
		if err != nil {
			return nil, err
		}
		return nil, errPass
	}
	cwdRel, ok := repoRel(repoRoot, cwd)
	if !ok {
		return nil, errPass
	}
	return fileCommands(cmd, cmd.Argv[0], parsed.flags, cwdRel, files, ".")
}

func expandPM(ctx context.Context, repoRoot string, cmd model.Command, pm pmCmd) ([]model.Command, error) {
	cwd := absCWD(repoRoot, cmd.Cwd)
	var targets []wsPkg
	var err error
	if pm.isFanout() {
		targets, err = pm.targets(ctx, cwd)
	} else {
		targets, err = cwdTarget(cwd)
	}
	if err != nil {
		return nil, err
	}
	var out []model.Command
	for _, pkg := range targets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if pm.isFanout() && !pkg.hasTest {
			continue
		}
		files, flags, ok, err := tryFileSplit(ctx, pkg)
		if err != nil {
			return nil, err
		}
		if ok && len(files) >= 2 {
			cwdRel, okRel := repoRel(repoRoot, pkg.abs)
			if !okRel {
				return nil, errPass
			}
			cmds, err := fileCommands(cmd, "node", flags, cwdRel, files, pkg.rel)
			if err != nil {
				return nil, err
			}
			out = append(out, cmds...)
			continue
		}
		if !pm.isFanout() {
			return nil, errPass
		}
		child, err := workspaceCommand(cmd, pm, pkg)
		if err != nil {
			return nil, err
		}
		out = append(out, child)
	}
	return out, nil
}

func fileCommands(parent model.Command, bin string, flags []string, cwdRel string, files []string, prefix string) ([]model.Command, error) {
	files = dedupe(files)
	out := make([]model.Command, 0, len(files))
	for _, file := range files {
		if cmdsplit.Escapes(file) {
			return nil, errPass
		}
		unit := joinRel(prefix, file)
		if cmdsplit.Escapes(unit) {
			return nil, errPass
		}
		argv := make([]string, 0, 2+len(flags))
		argv = append(argv, bin)
		argv = append(argv, flags...)
		argv = append(argv, file)
		out = append(out, model.Command{
			Name: cmdsplit.ChildName(parent.Name, unit),
			Argv: argv,
			Cwd:  cwdRel,
			Lang: append([]string(nil), parent.Lang...),
		})
	}
	return out, nil
}

func workspaceCommand(parent model.Command, pm pmCmd, pkg wsPkg) (model.Command, error) {
	if pkg.rel == "" || cmdsplit.Escapes(pkg.rel) {
		return model.Command{}, errPass
	}
	var argv []string
	switch pm.kind {
	case kindNPM:
		argv = append(argv, pm.bin)
		argv = append(argv, pm.kept...)
		argv = append(argv, "test", "--workspace="+pkg.rel)
	case kindPNPM:
		filter := "./" + pkg.rel
		if pkg.rel == "." {
			filter = "."
		}
		argv = append(argv, pm.bin)
		argv = append(argv, pm.kept...)
		argv = append(argv, "--filter", filter, "test")
	case kindYarn:
		if pkg.name == "" {
			return model.Command{}, errPass
		}
		argv = append(argv, pm.bin)
		argv = append(argv, pm.kept...)
		argv = append(argv, "workspace", pkg.name, "test")
	default:
		return model.Command{}, errPass
	}
	return model.Command{
		Name: cmdsplit.ChildName(parent.Name, pkg.rel),
		Argv: argv,
		Cwd:  parent.Cwd,
		Lang: append([]string(nil), parent.Lang...),
	}, nil
}

func tryFileSplit(ctx context.Context, pkg wsPkg) ([]string, []string, bool, error) {
	if !pkg.hasTest || pkg.test == "" {
		return nil, nil, false, nil
	}
	words, ok := shellWords(pkg.test)
	if !ok || len(words) == 0 {
		return nil, nil, false, nil
	}
	base := baseName(words[0])
	if base != "node" && base != "nodejs" {
		return nil, nil, false, nil
	}
	parsed := parseNodeArgs(words[1:])
	if !parsed.sawTest || parsed.block {
		return nil, nil, false, nil
	}
	files, discOK, err := discover(ctx, pkg.abs, parsed.positionals, parsed.includeTS)
	if err != nil || !discOK {
		return nil, nil, false, err
	}
	return files, parsed.flags, true, nil
}

// discover lists the files node --test would run.
// ok is false when a positional is a directory, is missing, or is a glob this
// package cannot expand. Node 22 executes a directory positional as a module,
// so rewriting it into the files inside would change the command.
func discover(ctx context.Context, cwd string, positionals []string, includeTS bool) ([]string, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if len(positionals) == 0 {
		files, err := matchPatterns(ctx, cwd, defaultPatterns(includeTS))
		if err != nil {
			return nil, false, err
		}
		return files, true, nil
	}
	var files []string
	for _, arg := range positionals {
		kind, rel, pattern := classify(cwd, arg)
		switch kind {
		case posBad, posDir, posMissing:
			return nil, false, nil
		case posFile:
			files = append(files, rel)
		case posGlob:
			matched, err := matchPatterns(ctx, cwd, []string{pattern})
			if err != nil {
				return nil, false, err
			}
			files = append(files, matched...)
		}
	}
	return dedupe(files), true, nil
}

const (
	posFile = iota
	posDir
	posGlob
	posMissing
	posBad
)

func classify(cwd, arg string) (kind int, rel, pattern string) {
	if strings.ContainsAny(arg, "*?") {
		if strings.ContainsAny(arg, "{}[]") {
			return posBad, "", ""
		}
		pat, ok := relPattern(cwd, arg)
		if !ok {
			return posBad, "", ""
		}
		return posGlob, "", pat
	}
	abs := arg
	if !filepath.IsAbs(arg) {
		abs = filepath.Join(cwd, filepath.FromSlash(arg))
	}
	abs = filepath.Clean(abs)
	r, err := filepath.Rel(cwd, abs)
	if err != nil || cmdsplit.Escapes(r) {
		return posBad, "", ""
	}
	rel = filepath.ToSlash(r)
	st, err := os.Stat(abs)
	if err != nil {
		if os.IsNotExist(err) {
			return posMissing, "", ""
		}
		return posBad, "", ""
	}
	if st.IsDir() {
		return posDir, rel, ""
	}
	if !st.Mode().IsRegular() {
		return posBad, "", ""
	}
	return posFile, rel, ""
}

func relPattern(cwd, arg string) (string, bool) {
	var rel string
	if filepath.IsAbs(arg) {
		r, err := filepath.Rel(cwd, filepath.Clean(arg))
		if err != nil || cmdsplit.Escapes(r) {
			return "", false
		}
		rel = filepath.ToSlash(r)
	} else {
		rel = strings.TrimPrefix(filepath.ToSlash(arg), "./")
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == ".." {
			return "", false
		}
	}
	if strings.ContainsAny(rel, "{}[]") {
		return "", false
	}
	return rel, true
}

// defaultPatterns are the files node --test runs when no path is given.
// TypeScript patterns are included unless --no-strip-types or
// --no-experimental-strip-types is set. Node 24's name is --no-strip-types.
// Brace forms are written out; MatchGlob has no brace expansion.
func defaultPatterns(includeTS bool) []string {
	exts := []string{".js", ".cjs", ".mjs"}
	if includeTS {
		exts = append(exts, ".ts", ".cts", ".mts")
	}
	var out []string
	for _, ext := range exts {
		out = append(out,
			"**/*"+".test"+ext,
			"**/*"+"-test"+ext,
			"**/*"+"_test"+ext,
			"**/test-*"+ext,
			"**/test"+ext,
			"**/test/**/*"+ext,
		)
	}
	return out
}

func matchPatterns(ctx context.Context, root string, patterns []string) ([]string, error) {
	var files []string
	err := walkTree(ctx, root, func(path string, d fs.DirEntry) error {
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if cmdsplit.Escapes(rel) {
			return errPass
		}
		rel = filepath.ToSlash(rel)
		for _, pattern := range patterns {
			if config.MatchGlob(pattern, rel) {
				files = append(files, rel)
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

func walkTree(ctx context.Context, root string, fn func(path string, d fs.DirEntry) error) error {
	root = filepath.Clean(root)
	if err := ctx.Err(); err != nil {
		return err
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d.IsDir() && path != root {
			name := d.Name()
			if name == "node_modules" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
		}
		return fn(path, d)
	})
}

type wsPkg struct {
	abs     string
	rel     string
	name    string
	test    string
	hasTest bool
}

type pkgInfo struct {
	name        string
	test        string
	hasTest     bool
	patterns    []string
	hasPatterns bool
	patternsOK  bool
}

func cwdTarget(cwd string) ([]wsPkg, error) {
	info, err := readPkg(cwd)
	if err != nil {
		return nil, err
	}
	return []wsPkg{{
		abs:     cwd,
		rel:     ".",
		name:    info.name,
		test:    info.test,
		hasTest: info.hasTest,
	}}, nil
}

func (p pmCmd) targets(ctx context.Context, cwd string) ([]wsPkg, error) {
	// pnpm -r --filter also walks dependencies. npm --workspaces with
	// --workspace does too little or too much depending on the version.
	// Leave those combinations whole.
	if len(p.selectors) > 0 && p.allWorkspaces && (p.kind == kindPNPM || p.kind == kindNPM) {
		return nil, errPass
	}
	patterns, err := p.workspacePatterns(cwd)
	if err != nil {
		return nil, err
	}
	dirs, err := workspaceDirs(ctx, cwd, patterns)
	if err != nil {
		return nil, err
	}
	pkgs, err := loadDirs(ctx, cwd, dirs)
	if err != nil {
		return nil, err
	}
	switch p.kind {
	case kindNPM:
		if p.allWorkspaces {
			pkgs = without(pkgs, cwd)
			if p.includeRoot {
				return withRoot(pkgs, cwd)
			}
			return pkgs, nil
		}
		return selectNPM(pkgs, cwd, p.selectors)
	case kindPNPM:
		if len(p.selectors) > 0 {
			return selectFilters(pkgs, p.selectors)
		}
		return pkgs, nil
	case kindYarn:
		if p.yarnName != "" {
			return selectName(pkgs, p.yarnName)
		}
		return pkgs, nil
	default:
		return nil, errPass
	}
}

func (p pmCmd) workspacePatterns(cwd string) ([]string, error) {
	if p.kind == kindPNPM {
		return readPnpmPatterns(filepath.Join(cwd, "pnpm-workspace.yaml"))
	}
	info, err := readPkg(cwd)
	if err != nil {
		return nil, err
	}
	if !info.patternsOK || !info.hasPatterns {
		return nil, errPass
	}
	return info.patterns, nil
}

func readPkg(dir string) (pkgInfo, error) {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return pkgInfo{}, err
	}
	var raw struct {
		Name       json.RawMessage            `json:"name"`
		Scripts    map[string]json.RawMessage `json:"scripts"`
		Workspaces json.RawMessage            `json:"workspaces"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return pkgInfo{}, err
	}
	info := pkgInfo{patternsOK: true}
	if len(raw.Name) > 0 && string(raw.Name) != "null" {
		var name string
		if json.Unmarshal(raw.Name, &name) == nil {
			info.name = name
		}
	}
	if raw.Scripts != nil {
		if test, ok := raw.Scripts["test"]; ok && len(test) > 0 && string(test) != "null" {
			var script string
			if json.Unmarshal(test, &script) == nil {
				if script != "" {
					info.hasTest = true
					info.test = script
				}
			} else {
				info.hasTest = true
			}
		}
	}
	patterns, present, ok := parseWorkspaces(raw.Workspaces)
	info.patternsOK = ok
	info.hasPatterns = present
	info.patterns = patterns
	return info, nil
}

func parseWorkspaces(raw json.RawMessage) ([]string, bool, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, false, true
	}
	var arr []string
	if json.Unmarshal(raw, &arr) == nil {
		return arr, true, true
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil {
		return nil, true, false
	}
	pkgs, exists := obj["packages"]
	if !exists || string(pkgs) == "null" {
		return nil, true, false
	}
	if json.Unmarshal(pkgs, &arr) != nil {
		return nil, true, false
	}
	return arr, true, true
}

func workspaceDirs(ctx context.Context, root string, patterns []string) ([]string, error) {
	if len(patterns) == 0 {
		return nil, errPass
	}
	root = filepath.Clean(root)
	var literals []string
	var globs []string
	for _, pattern := range patterns {
		if strings.TrimSpace(pattern) == "" || strings.ContainsAny(pattern, "{}![]?") {
			return nil, errPass
		}
		pattern = trimDotSlash(pattern)
		if strings.ContainsAny(pattern, "{}![]?") {
			return nil, errPass
		}
		if pattern == "." {
			literals = append(literals, root)
			continue
		}
		if strings.Contains(pattern, "*") {
			globs = append(globs, pattern)
			continue
		}
		abs := filepath.Clean(filepath.Join(root, filepath.FromSlash(pattern)))
		rel, err := filepath.Rel(root, abs)
		if err != nil || cmdsplit.Escapes(rel) {
			return nil, errPass
		}
		literals = append(literals, abs)
	}
	seen := map[string]struct{}{}
	var dirs []string
	add := func(abs string) {
		abs = filepath.Clean(abs)
		if _, ok := seen[abs]; ok {
			return
		}
		if !hasPackageJSON(abs) {
			return
		}
		seen[abs] = struct{}{}
		dirs = append(dirs, abs)
	}
	for _, abs := range literals {
		add(abs)
	}
	if len(globs) == 0 {
		return dirs, nil
	}
	err := walkTree(ctx, root, func(path string, d fs.DirEntry) error {
		if !d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if cmdsplit.Escapes(rel) {
			return errPass
		}
		rel = filepath.ToSlash(rel)
		for _, pattern := range globs {
			if config.MatchGlob(pattern, rel) {
				add(path)
				break
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return dirs, nil
}

func hasPackageJSON(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "package.json"))
	return err == nil && st.Mode().IsRegular()
}

func loadDirs(ctx context.Context, cwd string, dirs []string) ([]wsPkg, error) {
	var out []wsPkg
	for _, dir := range dirs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		rel, ok := relTo(cwd, dir)
		if !ok {
			return nil, errPass
		}
		info, err := readPkg(dir)
		if err != nil {
			return nil, err
		}
		out = append(out, wsPkg{
			abs:     filepath.Clean(dir),
			rel:     rel,
			name:    info.name,
			test:    info.test,
			hasTest: info.hasTest,
		})
	}
	return out, nil
}

func without(pkgs []wsPkg, abs string) []wsPkg {
	abs = filepath.Clean(abs)
	var out []wsPkg
	for _, pkg := range pkgs {
		if filepath.Clean(pkg.abs) == abs {
			continue
		}
		out = append(out, pkg)
	}
	return out
}

func withRoot(pkgs []wsPkg, root string) ([]wsPkg, error) {
	root = filepath.Clean(root)
	for _, pkg := range pkgs {
		if filepath.Clean(pkg.abs) == root {
			return pkgs, nil
		}
	}
	if !hasPackageJSON(root) {
		return nil, errPass
	}
	info, err := readPkg(root)
	if err != nil {
		return nil, err
	}
	return append(pkgs, wsPkg{
		abs:     root,
		rel:     ".",
		name:    info.name,
		test:    info.test,
		hasTest: info.hasTest,
	}), nil
}

func selectNPM(pkgs []wsPkg, cwd string, selectors []string) ([]wsPkg, error) {
	seen := map[string]struct{}{}
	var out []wsPkg
	for _, sel := range selectors {
		pkg, ok, err := matchNPM(pkgs, cwd, sel)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errPass
		}
		key := filepath.Clean(pkg.abs)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, pkg)
	}
	if len(out) == 0 {
		return nil, errPass
	}
	return out, nil
}

func matchNPM(pkgs []wsPkg, cwd, sel string) (wsPkg, bool, error) {
	trimmed := trimDotSlash(sel)
	absSel := filepath.Clean(filepath.Join(cwd, filepath.FromSlash(trimmed)))
	for _, pkg := range pkgs {
		if pkg.rel == trimmed || filepath.Clean(pkg.abs) == absSel {
			return pkg, true, nil
		}
	}
	found := -1
	for i := range pkgs {
		if pkgs[i].name != "" && pkgs[i].name == sel {
			if found >= 0 {
				return wsPkg{}, false, nil
			}
			found = i
		}
	}
	if found >= 0 {
		return pkgs[found], true, nil
	}
	return wsPkg{}, false, nil
}

func selectFilters(pkgs []wsPkg, filters []string) ([]wsPkg, error) {
	seen := map[string]struct{}{}
	var out []wsPkg
	for _, filter := range filters {
		matched := 0
		for _, pkg := range pkgs {
			match, ok := matchFilter(pkg, filter)
			if !ok {
				return nil, errPass
			}
			if !match {
				continue
			}
			matched++
			key := filepath.Clean(pkg.abs)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, pkg)
		}
		if matched == 0 {
			return nil, errPass
		}
	}
	if len(out) == 0 {
		return nil, errPass
	}
	return out, nil
}

func matchFilter(pkg wsPkg, filter string) (bool, bool) {
	if strings.ContainsAny(filter, "{}![]") || strings.Contains(filter, "...") || strings.TrimSpace(filter) == "" {
		return false, false
	}
	f := filepath.ToSlash(filter)
	if strings.Contains(f, "/") || strings.HasPrefix(f, ".") {
		pat := trimDotSlash(f)
		if pkg.rel == pat || config.MatchGlob(pat, pkg.rel) {
			return true, true
		}
		return false, true
	}
	if pkg.name == "" {
		return false, true
	}
	if strings.ContainsAny(f, "*?") {
		return config.MatchGlob(f, pkg.name), true
	}
	return pkg.name == f, true
}

func selectName(pkgs []wsPkg, name string) ([]wsPkg, error) {
	var out []wsPkg
	for _, pkg := range pkgs {
		if pkg.name == name {
			out = append(out, pkg)
		}
	}
	if len(out) == 0 {
		return nil, errPass
	}
	return out, nil
}

func readPnpmPatterns(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parsePnpmWorkspace(b)
}

// parsePnpmWorkspace reads the packages list of a pnpm-workspace.yaml.
// Only a block sequence of plain scalars is accepted. Anchors, merge keys,
// and nested values refuse the split.
func parsePnpmWorkspace(b []byte) ([]string, error) {
	if bytes.HasPrefix(b, []byte{0xEF, 0xBB, 0xBF}) {
		b = b[3:]
	}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	found := false
	var pkgs []string
	for _, line := range strings.Split(text, "\n") {
		stripped := stripYAMLComment(line)
		if !found {
			if strings.TrimSpace(stripped) == "packages:" && !strings.HasPrefix(stripped, " ") && !strings.HasPrefix(stripped, "\t") {
				found = true
			}
			continue
		}
		if strings.TrimSpace(stripped) == "" {
			continue
		}
		indent, rest, ok := yamlIndent(stripped)
		if !ok {
			return nil, errPass
		}
		rest = strings.TrimSpace(rest)
		if rest == "" {
			continue
		}
		if indent == 0 && !strings.HasPrefix(rest, "- ") && rest != "-" {
			break
		}
		if strings.Contains(rest, "&") || strings.Contains(rest, "<<") {
			return nil, errPass
		}
		if !strings.HasPrefix(rest, "- ") {
			return nil, errPass
		}
		scalar, ok := yamlScalar(strings.TrimSpace(rest[2:]))
		if !ok {
			return nil, errPass
		}
		pkgs = append(pkgs, scalar)
	}
	if !found {
		return nil, errPass
	}
	return pkgs, nil
}

func stripYAMLComment(line string) string {
	inSingle, inDouble := false, false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '\\' && inDouble {
			i++
			continue
		}
		if c == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if c == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if c == '#' && !inSingle && !inDouble {
			return line[:i]
		}
	}
	return line
}

func yamlIndent(line string) (int, string, bool) {
	i := 0
	for i < len(line) {
		if line[i] == ' ' {
			i++
			continue
		}
		if line[i] == '\t' {
			return 0, "", false
		}
		break
	}
	return i, line[i:], true
}

func yamlScalar(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	if s[0] == '"' || s[0] == '\'' {
		return unquoteYAML(s)
	}
	if strings.ContainsAny(s, "{}[]&,:!|>%`\"'") || isYAMLAlias(s) {
		return "", false
	}
	return s, true
}

func isYAMLAlias(s string) bool {
	if !strings.HasPrefix(s, "*") || len(s) < 2 {
		return false
	}
	rest := s[1:]
	if strings.HasPrefix(rest, "*") || strings.Contains(rest, "/") || strings.Contains(rest, ".") {
		return false
	}
	return true
}

func unquoteYAML(s string) (string, bool) {
	if len(s) < 2 {
		return "", false
	}
	q := s[0]
	if (q != '"' && q != '\'') || s[len(s)-1] != q {
		return "", false
	}
	inner := s[1 : len(s)-1]
	if q == '\'' {
		if strings.Contains(strings.ReplaceAll(inner, "''", ""), "'") {
			return "", false
		}
		return strings.ReplaceAll(inner, "''", "'"), true
	}
	var b strings.Builder
	for i := 0; i < len(inner); i++ {
		if inner[i] == '"' {
			return "", false
		}
		if inner[i] != '\\' {
			b.WriteByte(inner[i])
			continue
		}
		if i+1 >= len(inner) {
			return "", false
		}
		i++
		switch inner[i] {
		case '\\', '"', '/':
			b.WriteByte(inner[i])
		default:
			return "", false
		}
	}
	return b.String(), true
}

func absCWD(repoRoot, cwd string) string {
	if cwd == "" {
		cwd = "."
	}
	cwd = filepath.FromSlash(cwd)
	if filepath.IsAbs(cwd) {
		return filepath.Clean(cwd)
	}
	if repoRoot == "" {
		repoRoot = "."
	}
	return filepath.Clean(filepath.Join(repoRoot, cwd))
}

func repoRel(repoRoot, abs string) (string, bool) {
	if repoRoot == "" {
		repoRoot = "."
	}
	return relTo(repoRoot, abs)
}

func relTo(base, abs string) (string, bool) {
	rel, err := filepath.Rel(filepath.Clean(base), filepath.Clean(abs))
	if err != nil || cmdsplit.Escapes(rel) {
		return "", false
	}
	if rel == "." {
		return ".", true
	}
	return filepath.ToSlash(rel), true
}

func trimDotSlash(p string) string {
	p = filepath.ToSlash(strings.TrimSpace(p))
	p = strings.TrimPrefix(p, "./")
	for strings.HasSuffix(p, "/") && len(p) > 1 {
		p = strings.TrimSuffix(p, "/")
	}
	if p == "" {
		return "."
	}
	return p
}

func joinRel(prefix, rel string) string {
	rel = strings.TrimPrefix(filepath.ToSlash(rel), "./")
	prefix = strings.TrimPrefix(filepath.ToSlash(prefix), "./")
	if prefix == "" || prefix == "." {
		return rel
	}
	if rel == "" || rel == "." {
		return prefix
	}
	return prefix + "/" + rel
}

func dedupe(in []string) []string {
	if len(in) < 2 {
		return in
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
