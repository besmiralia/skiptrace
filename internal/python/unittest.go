package python

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

func expandUnittest(ctx context.Context, cwd string, inv invocation) ([]string, []string, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if len(inv.args) > 0 && strings.EqualFold(inv.args[0], "discover") {
		// Discovery can add the import root even when Python's safe-path
		// options suppress the working directory for a direct file selection.
		if os.Getenv("PYTHONSAFEPATH") != "" {
			return nil, nil, errLeave
		}
		for _, flag := range inv.prefix[1 : len(inv.prefix)-2] {
			if flag == "-I" || flag == "-P" {
				return nil, nil, errLeave
			}
		}
		return discoverUnittest(ctx, cwd, inv.args[1:])
	}
	return selectUnittest(cwd, inv.args)
}

type discoverSpec struct {
	start   string
	pattern string
	top     string
	topSet  bool
	kept    []string
}

func discoverUnittest(ctx context.Context, cwd string, args []string) ([]string, []string, error) {
	spec, err := parseDiscover(args)
	if err != nil {
		return nil, nil, err
	}
	if spec.start == "" || !simpleGlob(spec.pattern) {
		return nil, nil, errLeave
	}
	if spec.topSet && spec.top == "" {
		return nil, nil, errLeave
	}
	startAbs := absPath(cwd, spec.start)
	topAbs := startAbs
	if spec.topSet {
		topAbs = absPath(cwd, spec.top)
	}
	// File arguments are imported relative to cwd, while discover adds its
	// top-level directory to sys.path. Preserve discovery if those differ.
	if topAbs != filepath.Clean(cwd) {
		return nil, nil, errLeave
	}
	if startAbs != topAbs && !regularFile(filepath.Join(startAbs, "__init__.py")) {
		return nil, nil, errLeave
	}
	files, err := walkTree(ctx, cwd, startAbs,
		func(name, _ string) bool { return !skipUnittestDir(name) },
		func(name, _ string) bool {
			ok, err := filepath.Match(spec.pattern, name)
			return err == nil && ok
		},
	)
	if err != nil {
		return nil, nil, err
	}
	return spec.kept, files, nil
}

func parseDiscover(args []string) (discoverSpec, error) {
	spec := discoverSpec{start: ".", pattern: "test*.py"}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			if i+1 != len(args) {
				return discoverSpec{}, errLeave
			}
			break
		}
		if a == "-h" || a == "--help" {
			return discoverSpec{}, errLeave
		}
		switch {
		case a == "-s" || a == "--start-directory":
			v, err := nextArg(args, &i)
			if err != nil {
				return discoverSpec{}, err
			}
			spec.start = v
		case strings.HasPrefix(a, "--start-directory="):
			spec.start = strings.TrimPrefix(a, "--start-directory=")
		case a == "-p" || a == "--pattern":
			v, err := nextArg(args, &i)
			if err != nil {
				return discoverSpec{}, err
			}
			spec.pattern = v
		case strings.HasPrefix(a, "--pattern="):
			spec.pattern = strings.TrimPrefix(a, "--pattern=")
		case a == "-t" || a == "--top-level-directory":
			v, err := nextArg(args, &i)
			if err != nil {
				return discoverSpec{}, err
			}
			spec.top = v
			spec.topSet = true
		case strings.HasPrefix(a, "--top-level-directory="):
			spec.top = strings.TrimPrefix(a, "--top-level-directory=")
			spec.topSet = true
		case unittestBool(a):
			spec.kept = append(spec.kept, a)
		case a == "-k" || a == "--durations":
			v, err := nextArg(args, &i)
			if err != nil {
				return discoverSpec{}, err
			}
			spec.kept = append(spec.kept, a, v)
		case strings.HasPrefix(a, "--durations="):
			spec.kept = append(spec.kept, a)
		case strings.HasPrefix(a, "-k") && len(a) > 2:
			spec.kept = append(spec.kept, a)
		default:
			return discoverSpec{}, errLeave
		}
	}
	return spec, nil
}

func selectUnittest(cwd string, args []string) ([]string, []string, error) {
	flags, paths, err := parseSelection(args)
	if err != nil {
		return nil, nil, err
	}
	// Python 3.12 does not discover when discover is absent and no tests are named.
	if len(paths) == 0 {
		return flags, nil, nil
	}
	files := make([]string, 0, len(paths))
	seen := map[string]struct{}{}
	for _, arg := range paths {
		rel, ok := resolveUnittestArg(cwd, arg)
		if !ok {
			return nil, nil, errLeave
		}
		if _, dup := seen[rel]; dup {
			continue
		}
		seen[rel] = struct{}{}
		files = append(files, rel)
	}
	return flags, files, nil
}

func parseSelection(args []string) ([]string, []string, error) {
	var flags, paths []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			paths = append(paths, args[i+1:]...)
			return flags, paths, nil
		}
		if a == "-h" || a == "--help" {
			return nil, nil, errLeave
		}
		switch {
		case unittestBool(a):
			flags = append(flags, a)
		case a == "-k" || a == "--durations":
			v, err := nextArg(args, &i)
			if err != nil {
				return nil, nil, err
			}
			flags = append(flags, a, v)
		case strings.HasPrefix(a, "--durations="):
			flags = append(flags, a)
		case strings.HasPrefix(a, "-k") && len(a) > 2:
			flags = append(flags, a)
		case strings.HasPrefix(a, "-"):
			return nil, nil, errLeave
		default:
			paths = append(paths, a)
		}
	}
	return flags, paths, nil
}

func unittestBool(a string) bool {
	switch a {
	case "-v", "--verbose", "-q", "--quiet", "-b", "--buffer", "-c", "--catch", "--locals":
		return true
	default:
		return false
	}
}

func nextArg(args []string, i *int) (string, error) {
	if *i+1 >= len(args) {
		return "", errLeave
	}
	*i++
	return args[*i], nil
}

func skipUnittestDir(name string) bool {
	return name == "__pycache__" || name == "node_modules" || strings.HasPrefix(name, ".")
}

// simpleGlob is a pattern of letters, digits, and the characters _ - . * ?.
// Anything else can hide metacharacters filepath.Match would interpret.
func simpleGlob(p string) bool {
	if p == "" {
		return false
	}
	for _, r := range p {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-' || r == '.' || r == '*' || r == '?':
		default:
			return false
		}
	}
	return true
}

func resolveUnittestArg(cwd, arg string) (string, bool) {
	if arg == "" || strings.Contains(arg, "::") {
		return "", false
	}
	if unittestPathLike(cwd, arg) {
		return existingFileRel(cwd, arg)
	}
	return moduleToFile(cwd, arg)
}

func unittestPathLike(cwd, arg string) bool {
	if strings.ContainsAny(arg, `/\`) || strings.HasSuffix(arg, ".py") {
		return true
	}
	abs := arg
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(cwd, arg)
	}
	_, err := os.Stat(abs)
	return err == nil
}

func existingFileRel(cwd, arg string) (string, bool) {
	abs := arg
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(cwd, filepath.FromSlash(arg))
	}
	info, err := os.Stat(abs)
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	rel, err := slashRel(cwd, abs)
	if err != nil {
		return "", false
	}
	return rel, true
}

// moduleToFile maps a dotted module to one file. tests.test_a is
// tests/test_a.py. A package maps to its __init__.py. Two matches, a class
// or method suffix, or a name that is not a module leaves the command whole.
func moduleToFile(cwd, name string) (string, bool) {
	if strings.ContainsAny(name, `/\`) {
		return "", false
	}
	parts := strings.Split(name, ".")
	for _, p := range parts {
		if !pyIdent(p) {
			return "", false
		}
	}
	relBase := filepath.ToSlash(filepath.Join(parts...))
	fileRel := relBase + ".py"
	initRel := relBase + "/__init__.py"
	fileOK := regularFile(filepath.Join(cwd, filepath.FromSlash(fileRel)))
	initOK := regularFile(filepath.Join(cwd, filepath.FromSlash(initRel)))
	if fileOK == initOK {
		return "", false
	}
	if fileOK {
		return fileRel, true
	}
	return initRel, true
}

func pyIdent(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		switch {
		case r == '_':
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
