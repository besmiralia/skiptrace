package java

import (
	"bytes"
	"context"
	"encoding/xml"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/besmiralia/skiptrace/internal/cmdsplit"
	"github.com/besmiralia/skiptrace/internal/model"
)

// mavenOpt describes one Maven CLI flag. value flags take --name=value,
// -f=pom.xml, or the next argv. block flags are recognized so parsing stays
// aligned, and the command is not split. projects is -pl/--projects, which
// is rewritten per child. file is -f/--file. alsoMake means the user already
// asked for reactor dependencies.
type mavenOpt struct {
	value    bool
	block    bool
	projects bool
	alsoMake bool
	file     bool
}

var mavenLong = map[string]mavenOpt{
	"--file":                 {value: true, file: true},
	"--projects":             {value: true, projects: true},
	"--settings":             {value: true},
	"--global-settings":      {value: true},
	"--toolchains":           {value: true},
	"--log-file":             {value: true, block: true},
	"--activate-profiles":    {value: true},
	"--threads":              {value: true},
	"--builder":              {value: true, block: true},
	"--resume-from":          {value: true, block: true},
	"--offline":              {},
	"--batch-mode":           {},
	"--quiet":                {},
	"--debug":                {},
	"--errors":               {},
	"--show-version":         {},
	"--update-snapshots":     {},
	"--strict-checksums":     {},
	"--lax-checksums":        {},
	"--fail-at-end":          {},
	"--fail-fast":            {},
	"--fail-never":           {},
	"--no-transfer-progress": {},
	"--no-snapshot-updates":  {},
	"--update-plugins":       {},
	"--no-plugin-updates":    {},
	"--check-plugin-updates": {},
	"--no-plugin-registry":   {},
	"--also-make":            {alsoMake: true},
	"--non-recursive":        {block: true},
	"--version":              {block: true},
	"--also-make-dependents": {block: true},
}

var mavenShort = map[string]mavenOpt{
	"-f":   {value: true, file: true},
	"-pl":  {value: true, projects: true},
	"-s":   {value: true},
	"-gs":  {value: true},
	"-t":   {value: true},
	"-l":   {value: true, block: true},
	"-P":   {value: true},
	"-T":   {value: true},
	"-b":   {value: true, block: true},
	"-rf":  {value: true, block: true},
	"-o":   {},
	"-B":   {},
	"-q":   {},
	"-X":   {},
	"-e":   {},
	"-V":   {},
	"-U":   {},
	"-C":   {},
	"-c":   {},
	"-fae": {},
	"-ff":  {},
	"-fn":  {},
	"-ntp": {},
	"-nsu": {},
	"-up":  {},
	"-npu": {},
	"-cpu": {},
	"-npr": {},
	"-am":  {alsoMake: true},
	"-N":   {block: true},
	"-v":   {block: true},
	"-amd": {block: true},
}

type mavenCmd struct {
	bin       string
	flags     []string
	goals     []string
	plValues  []string
	hasPL     bool
	file      string
	fileSet   bool
	alsoMake  bool
	runsTests bool
	block     bool
}

func mavenBin(name string) bool {
	switch strings.ToLower(filepath.Base(name)) {
	case "mvn", "mvn.cmd", "mvnw", "mvnw.cmd":
		return true
	default:
		return false
	}
}

func parseMaven(argv []string) (mavenCmd, bool) {
	if len(argv) == 0 || !mavenBin(argv[0]) {
		return mavenCmd{}, false
	}
	p := mavenCmd{bin: argv[0]}
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		if a == "" || a == "-" || !strings.HasPrefix(a, "-") {
			if a == "test" || a == "verify" {
				p.runsTests = true
			}
			p.goals = append(p.goals, a)
			continue
		}
		if strings.HasPrefix(a, "-D") {
			if a == "-D" {
				p.block = true
			}
			p.flags = append(p.flags, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			key, val, hasVal := splitAssign(a, "--")
			spec, known := mavenLong[key]
			if !known {
				if hasVal {
					p.flags = append(p.flags, a)
					continue
				}
				p.block = true
				continue
			}
			if spec.value {
				if !hasVal {
					if i+1 >= len(argv) {
						p.block = true
						return p, true
					}
					i++
					val = argv[i]
					if !spec.projects {
						p.flags = append(p.flags, a, val)
					}
				} else if !spec.projects {
					p.flags = append(p.flags, a)
				}
				applyMavenValue(&p, spec, val)
				continue
			}
			p.flags = append(p.flags, a)
			applyMavenBool(&p, spec)
			continue
		}
		// -Pdev is one token. -P alone and -P=dev are the value form.
		if strings.HasPrefix(a, "-P") && a != "-P" && !strings.Contains(a, "=") {
			p.flags = append(p.flags, a)
			continue
		}
		key, val, hasVal := splitAssign(a, "-")
		spec, known := mavenShort[key]
		if !known {
			p.block = true
			continue
		}
		if spec.value {
			if !hasVal {
				if i+1 >= len(argv) {
					p.block = true
					return p, true
				}
				i++
				val = argv[i]
				if !spec.projects {
					p.flags = append(p.flags, a, val)
				}
			} else if !spec.projects {
				p.flags = append(p.flags, a)
			}
			applyMavenValue(&p, spec, val)
			continue
		}
		if hasVal {
			p.block = true
			continue
		}
		p.flags = append(p.flags, a)
		applyMavenBool(&p, spec)
	}
	return p, true
}

func splitAssign(token, prefix string) (key, val string, hasVal bool) {
	rest := token[len(prefix):]
	if i := strings.IndexByte(rest, '='); i >= 0 {
		return token[:len(prefix)+i], rest[i+1:], true
	}
	return token, "", false
}

func applyMavenValue(p *mavenCmd, spec mavenOpt, val string) {
	if spec.block {
		p.block = true
	}
	if spec.projects {
		p.hasPL = true
		p.plValues = append(p.plValues, val)
	}
	if spec.file {
		p.file = val
		p.fileSet = true
	}
}

func applyMavenBool(p *mavenCmd, spec mavenOpt) {
	if spec.block {
		p.block = true
	}
	if spec.alsoMake {
		p.alsoMake = true
	}
}

func (p mavenCmd) selectors() (sels []string, plain bool) {
	plain = true
	for _, v := range p.plValues {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" || !plainSelector(part) {
				plain = false
			}
			if part != "" {
				sels = append(sels, part)
			}
		}
	}
	if len(sels) == 0 {
		plain = false
	}
	return sels, plain
}

func plainSelector(s string) bool {
	if strings.ContainsAny(s, ":!?*") {
		return false
	}
	return !leavesWorkDir(s)
}

func expandMaven(ctx context.Context, repoRoot string, cmd model.Command, p mavenCmd) ([]model.Command, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p.block {
		return []model.Command{cmd}, nil
	}
	var units []string
	if p.hasPL {
		sels, plain := p.selectors()
		if !plain || len(sels) < 2 {
			return []model.Command{cmd}, nil
		}
		units = sels
	} else {
		cwd := filepath.Join(repoRoot, filepath.FromSlash(cmd.Cwd))
		found, err := discoverMaven(ctx, cwd, p)
		if err != nil {
			return keepWhole(ctx, cmd, err)
		}
		if len(found) < 2 {
			return []model.Command{cmd}, nil
		}
		units = found
	}
	out := make([]model.Command, 0, len(units))
	for _, unit := range units {
		if leavesWorkDir(unit) {
			return []model.Command{cmd}, nil
		}
		out = append(out, model.Command{
			Name: cmdsplit.ChildName(cmd.Name, unit),
			Argv: mavenArgv(p, unit),
			Cwd:  cmd.Cwd,
			Lang: copyLang(cmd.Lang),
		})
	}
	cmdsplit.Sort(out)
	return out, nil
}

// mavenArgv keeps the original flags, then selects one reactor project.
// -am builds the reactor dependencies of that project, so a dependent module
// does not need a prior install. Goals stay in the order the user wrote them.
func mavenArgv(p mavenCmd, unit string) []string {
	argv := make([]string, 0, 1+len(p.flags)+len(p.goals)+4)
	argv = append(argv, p.bin)
	argv = append(argv, p.flags...)
	argv = append(argv, "-pl", unit)
	if !p.alsoMake {
		argv = append(argv, "-am")
	}
	argv = append(argv, p.goals...)
	return argv
}

func discoverMaven(ctx context.Context, cwd string, p mavenCmd) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pom, err := locatePOM(cwd, p)
	if err != nil {
		return nil, err
	}
	return walkPOM(ctx, cwd, pom, ".", map[string]bool{})
}

func locatePOM(cwd string, p mavenCmd) (string, error) {
	target := filepath.Join(cwd, "pom.xml")
	if p.fileSet {
		target = resolveAgainst(cwd, p.file)
	}
	st, err := os.Stat(target)
	if err != nil {
		return "", err
	}
	if st.IsDir() {
		pom := filepath.Join(target, "pom.xml")
		st, err = os.Stat(pom)
		if err != nil || !st.Mode().IsRegular() {
			return "", errKeepWhole
		}
		return pom, nil
	}
	if !st.Mode().IsRegular() {
		return "", errKeepWhole
	}
	return target, nil
}

func walkPOM(ctx context.Context, cwd, pomFile, plRel string, seen map[string]bool) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(pomFile)
	if err != nil {
		return nil, errKeepWhole
	}
	if seen[abs] {
		return nil, errKeepWhole
	}
	seen[abs] = true
	doc, err := readPOM(pomFile)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errKeepWhole
	}
	// A profile that adds modules depends on which profiles are active.
	// That set is not known here, so the reactor stays one command.
	if doc.profileModules {
		return nil, errKeepWhole
	}
	packaging := strings.TrimSpace(doc.packaging)
	if packaging == "" {
		packaging = "jar"
	}
	var out []string
	switch packaging {
	case "pom":
	case "jar", "war", "ear":
		modDir := filepath.Dir(pomFile)
		if _, ok := relToCwd(cwd, modDir); !ok || leavesWorkDir(plRel) {
			return nil, errKeepWhole
		}
		out = append(out, plRel)
	default:
		// Dropping an unknown packaging would skip that module's tests.
		return nil, errKeepWhole
	}
	base := filepath.Dir(pomFile)
	for _, module := range doc.modules {
		childPL, childDir, ok := childModule(plRel, module)
		if !ok {
			return nil, errKeepWhole
		}
		childPom := filepath.Join(base, filepath.FromSlash(childDir), "pom.xml")
		st, err := os.Stat(childPom)
		if err != nil || !st.Mode().IsRegular() {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, errKeepWhole
		}
		kids, err := walkPOM(ctx, cwd, childPom, childPL, seen)
		if err != nil {
			return nil, err
		}
		out = append(out, kids...)
	}
	return out, nil
}

func childModule(parentPL, module string) (pl, dir string, ok bool) {
	m := strings.TrimSpace(strings.ReplaceAll(module, "\\", "/"))
	if m == "" || strings.HasPrefix(m, "/") || filepath.IsAbs(m) {
		return "", "", false
	}
	m = path.Clean(m)
	if m == "." || leavesWorkDir(m) {
		return "", "", false
	}
	if parentPL == "." || parentPL == "" {
		pl = m
	} else {
		pl = path.Clean(parentPL + "/" + m)
	}
	if leavesWorkDir(pl) {
		return "", "", false
	}
	return pl, m, true
}

type pomDoc struct {
	packaging      string
	modules        []string
	profileModules bool
}

func readPOM(path string) (pomDoc, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return pomDoc{}, err
	}
	return parsePOM(bytes.NewReader(b))
}

// parsePOM reads project/packaging and project/modules/module by local name.
// The Maven xmlns is ignored. A modules element under any profile is recorded
// and the caller keeps the command whole.
func parsePOM(r io.Reader) (pomDoc, error) {
	dec := xml.NewDecoder(r)
	var doc pomDoc
	var stack []string
	var buf strings.Builder
	sawProject := false
	first := true
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return pomDoc{}, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if first {
				first = false
				if t.Name.Local != "project" {
					return pomDoc{}, errKeepWhole
				}
				sawProject = true
			}
			if t.Name.Local == "modules" && stackHas(stack, "profile") {
				doc.profileModules = true
			}
			stack = append(stack, t.Name.Local)
			buf.Reset()
		case xml.CharData:
			buf.Write(t)
		case xml.EndElement:
			if len(stack) == 0 || stack[len(stack)-1] != t.Name.Local {
				return pomDoc{}, errKeepWhole
			}
			text := strings.TrimSpace(buf.String())
			if stackIs(stack, "project", "packaging") {
				doc.packaging = text
			}
			if stackIs(stack, "project", "modules", "module") {
				doc.modules = append(doc.modules, text)
			}
			stack = stack[:len(stack)-1]
			buf.Reset()
		}
	}
	if !sawProject {
		return pomDoc{}, errKeepWhole
	}
	return doc, nil
}

func stackHas(stack []string, name string) bool {
	for _, s := range stack {
		if s == name {
			return true
		}
	}
	return false
}

func stackIs(stack []string, want ...string) bool {
	if len(stack) != len(want) {
		return false
	}
	for i := range want {
		if stack[i] != want[i] {
			return false
		}
	}
	return true
}
