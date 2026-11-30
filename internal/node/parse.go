package node

import (
	"strings"
)

// errPass tells Expand to return the original command. Any error other than a
// canceled context is fail-open: the tests still run.
var errPass = passError{}

type passError struct{}

func (passError) Error() string { return "leave the node command unchanged" }

// nflag is how a node option takes its argument, and whether splitting would
// change what the command does (one shared output, a watch loop, or no tests).
type nflag struct {
	value bool
	block bool
}

// nodeLong is the node flag set this strategy can rebuild.
// An unknown --name refuses the split: guessing whether it consumes the next
// argument could drop a file or keep a flag as a path. An unknown --name=value
// does not consume the next argument, so it stays on the command.
var nodeLong = map[string]nflag{
	"test":                           {},
	"experimental-strip-types":       {},
	"no-experimental-strip-types":    {},
	"no-strip-types":                 {},
	"experimental-transform-types":   {},
	"experimental-test-module-mocks": {},
	"test-randomize":                 {},
	"enable-source-maps":             {},
	"no-warnings":                    {},
	"test-force-exit":                {},
	"test-only":                      {},
	"test-update-snapshots":          {},
	"watch":                          {block: true},
	"watch-preserve-output":          {block: true},
	"experimental-test-coverage":     {block: true},
	"cpu-prof":                       {block: true},
	"heap-prof":                      {block: true},
	"prof":                           {block: true},
	"build-snapshot":                 {block: true},
	"print":                          {block: true},
	"check":                          {block: true},
	"help":                           {block: true},
	"version":                        {block: true},
	"interactive":                    {block: true},

	"allow-fs-read":                {value: true},
	"allow-fs-write":               {value: true},
	"disable-warning":              {value: true},
	"disable-proto":                {value: true},
	"experimental-loader":          {value: true},
	"loader":                       {value: true},
	"import":                       {value: true},
	"require":                      {value: true},
	"test-concurrency":             {value: true},
	"test-name-pattern":            {value: true},
	"test-reporter":                {value: true},
	"test-reporter-destination":    {value: true, block: true},
	"test-shard":                   {value: true, block: true},
	"test-skip-pattern":            {value: true},
	"test-timeout":                 {value: true},
	"test-coverage-branches":       {value: true},
	"test-coverage-exclude":        {value: true},
	"test-coverage-functions":      {value: true},
	"test-coverage-include":        {value: true},
	"test-coverage-lines":          {value: true},
	"experimental-test-isolation":  {value: true},
	"test-isolation":               {value: true},
	"experimental-test-tag-filter": {value: true},
	"test-global-setup":            {value: true},
	"test-random-seed":             {value: true},
	"test-rerun-failures":          {value: true, block: true},
	"watch-path":                   {value: true, block: true},
	"watch-kill-signal":            {value: true, block: true},
	"redirect-warnings":            {value: true, block: true},
	"eval":                         {value: true, block: true},
}

var nodeShort = map[string]nflag{
	"r": {value: true},
	"e": {value: true, block: true},
	"h": {block: true},
	"v": {block: true},
	"p": {block: true},
	"c": {block: true},
	"i": {block: true},
}

type nodeArgs struct {
	flags       []string
	positionals []string
	block       bool
	sawTest     bool
	includeTS   bool
}

func parseNodeArgs(args []string) nodeArgs {
	p := nodeArgs{includeTS: true}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			p.positionals = append(p.positionals, args[i+1:]...)
			return p
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			p.positionals = append(p.positionals, a)
			continue
		}
		if strings.HasPrefix(a, "--") {
			name, _, hasVal := strings.Cut(a[2:], "=")
			spec, ok := nodeLong[name]
			if !ok {
				if hasVal {
					p.flags = append(p.flags, a)
					continue
				}
				p.block = true
				return p
			}
			p.note(name)
			if spec.block {
				p.block = true
			}
			if spec.value && !hasVal {
				if i+1 >= len(args) {
					p.block = true
					return p
				}
				p.flags = append(p.flags, a, args[i+1])
				i++
				continue
			}
			p.flags = append(p.flags, a)
			continue
		}
		spec, _, hasVal, ok := lookupNodeShort(a)
		if !ok {
			p.block = true
			return p
		}
		if spec.block {
			p.block = true
		}
		if spec.value && !hasVal {
			if i+1 >= len(args) {
				p.block = true
				return p
			}
			p.flags = append(p.flags, a, args[i+1])
			i++
			continue
		}
		p.flags = append(p.flags, a)
	}
	return p
}

func (p *nodeArgs) note(name string) {
	switch name {
	case "test":
		p.sawTest = true
	case "experimental-strip-types":
		p.includeTS = true
	case "no-experimental-strip-types", "no-strip-types":
		p.includeTS = false
	}
}

func lookupNodeShort(a string) (spec nflag, val string, hasVal, ok bool) {
	body := strings.TrimPrefix(a, "-")
	if n, v, hv := strings.Cut(body, "="); hv {
		spec, ok = nodeShort[n]
		return spec, v, true, ok
	}
	if spec, ok = nodeShort[body]; ok {
		return spec, "", false, true
	}
	if len(body) > 1 {
		if spec, ok = nodeShort[body[:1]]; ok && spec.value {
			return spec, body[1:], true, true
		}
	}
	return nflag{}, "", false, false
}

func appliesNode(argv []string) bool {
	if len(argv) < 2 {
		return false
	}
	base := baseName(argv[0])
	if base != "node" && base != "nodejs" {
		return false
	}
	for _, a := range argv[1:] {
		if a == "--test" {
			return true
		}
	}
	return false
}

type pmKind int

const (
	kindNPM pmKind = iota
	kindPNPM
	kindYarn
)

type pmCmd struct {
	bin           string
	kind          pmKind
	kept          []string
	allWorkspaces bool
	includeRoot   bool
	selectors     []string
	yarnAll       bool
	yarnName      string
}

func (p pmCmd) isFanout() bool {
	return p.allWorkspaces || p.yarnAll || p.yarnName != "" || len(p.selectors) > 0
}

func parsePM(argv []string) (pmCmd, bool) {
	if len(argv) == 0 {
		return pmCmd{}, false
	}
	kind, ok := pmKindOf(argv[0])
	if !ok {
		return pmCmd{}, false
	}
	p := pmCmd{bin: argv[0], kind: kind}
	var pos []string
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		if a == "--" {
			return pmCmd{}, false
		}
		if a == "-" || !strings.HasPrefix(a, "-") {
			pos = append(pos, a)
			continue
		}
		if !p.consume(&i, argv) {
			return pmCmd{}, false
		}
	}
	yarnAll, yarnName, ok := matchScript(kind, pos)
	if !ok {
		return pmCmd{}, false
	}
	p.yarnAll = yarnAll
	p.yarnName = yarnName
	return p, true
}

func pmKindOf(argv0 string) (pmKind, bool) {
	base := baseName(argv0)
	base = strings.TrimSuffix(base, ".cmd")
	switch base {
	case "npm":
		return kindNPM, true
	case "pnpm":
		return kindPNPM, true
	case "yarn":
		return kindYarn, true
	default:
		return 0, false
	}
}

func baseName(path string) string {
	i := strings.LastIndexAny(path, `/\`)
	if i >= 0 {
		return path[i+1:]
	}
	return path
}

func (p *pmCmd) consume(i *int, argv []string) bool {
	switch p.kind {
	case kindNPM:
		return p.consumeNPM(i, argv)
	case kindPNPM:
		return p.consumePNPM(i, argv)
	case kindYarn:
		return p.consumeYarn(i, argv)
	default:
		return false
	}
}

func (p *pmCmd) consumeNPM(i *int, argv []string) bool {
	a := argv[*i]
	switch a {
	case "-s", "--silent", "-q", "--quiet", "--if-present", "--ignore-scripts":
		p.kept = append(p.kept, a)
		return true
	case "--workspaces", "--ws", "-ws":
		p.allWorkspaces = true
		return true
	case "--include-workspace-root":
		p.includeRoot = true
		return true
	case "-w", "--workspace":
		if *i+1 >= len(argv) {
			return false
		}
		*i++
		if argv[*i] == "" {
			return false
		}
		p.selectors = append(p.selectors, argv[*i])
		return true
	}
	if strings.HasPrefix(a, "-w=") {
		val := strings.TrimPrefix(a, "-w=")
		if val == "" {
			return false
		}
		p.selectors = append(p.selectors, val)
		return true
	}
	if strings.HasPrefix(a, "-ws=") {
		on, ok := parseBoolVal(true, strings.TrimPrefix(a, "-ws="))
		if !ok {
			return false
		}
		p.allWorkspaces = on
		return true
	}
	if strings.HasPrefix(a, "-s=") || strings.HasPrefix(a, "-q=") {
		_, val, _ := strings.Cut(a, "=")
		if _, ok := parseBoolVal(true, val); !ok {
			return false
		}
		p.kept = append(p.kept, a)
		return true
	}
	if !strings.HasPrefix(a, "--") {
		return false
	}
	name, val, hasVal := strings.Cut(a[2:], "=")
	if !hasVal {
		return false
	}
	switch name {
	case "silent", "quiet", "if-present", "ignore-scripts":
		if _, ok := parseBoolVal(true, val); !ok {
			return false
		}
		p.kept = append(p.kept, a)
		return true
	case "workspaces", "ws":
		on, ok := parseBoolVal(true, val)
		if !ok {
			return false
		}
		p.allWorkspaces = on
		return true
	case "include-workspace-root":
		on, ok := parseBoolVal(true, val)
		if !ok {
			return false
		}
		p.includeRoot = on
		return true
	case "workspace":
		if val == "" {
			return false
		}
		p.selectors = append(p.selectors, val)
		return true
	default:
		p.kept = append(p.kept, a)
		return true
	}
}

func (p *pmCmd) consumePNPM(i *int, argv []string) bool {
	a := argv[*i]
	switch a {
	case "--silent":
		p.kept = append(p.kept, a)
		return true
	case "-r", "--recursive":
		p.allWorkspaces = true
		return true
	case "--filter":
		if *i+1 >= len(argv) {
			return false
		}
		*i++
		if argv[*i] == "" {
			return false
		}
		p.selectors = append(p.selectors, argv[*i])
		return true
	}
	if !strings.HasPrefix(a, "--") {
		return false
	}
	name, val, hasVal := strings.Cut(a[2:], "=")
	if !hasVal {
		return false
	}
	switch name {
	case "silent":
		if _, ok := parseBoolVal(true, val); !ok {
			return false
		}
		p.kept = append(p.kept, a)
		return true
	case "recursive":
		on, ok := parseBoolVal(true, val)
		if !ok {
			return false
		}
		p.allWorkspaces = on
		return true
	case "filter":
		if val == "" {
			return false
		}
		p.selectors = append(p.selectors, val)
		return true
	default:
		p.kept = append(p.kept, a)
		return true
	}
}

func (p *pmCmd) consumeYarn(i *int, argv []string) bool {
	a := argv[*i]
	if a == "--silent" {
		p.kept = append(p.kept, a)
		return true
	}
	if !strings.HasPrefix(a, "--") {
		return false
	}
	name, val, hasVal := strings.Cut(a[2:], "=")
	if !hasVal {
		return false
	}
	if name == "silent" {
		if _, ok := parseBoolVal(true, val); !ok {
			return false
		}
	}
	p.kept = append(p.kept, a)
	return true
}

func parseBoolVal(hasVal bool, val string) (bool, bool) {
	if !hasVal {
		return true, true
	}
	switch strings.ToLower(val) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func matchScript(kind pmKind, pos []string) (yarnAll bool, yarnName string, ok bool) {
	switch {
	case len(pos) == 1 && pos[0] == "test":
		return false, "", true
	case len(pos) == 1 && pos[0] == "t" && kind == kindNPM:
		return false, "", true
	case len(pos) == 2 && pos[0] == "run" && pos[1] == "test":
		return false, "", true
	case kind == kindYarn && len(pos) == 3 && pos[0] == "workspaces" && pos[1] == "foreach" && pos[2] == "test":
		return true, "", true
	case kind == kindYarn && len(pos) == 4 && pos[0] == "workspaces" && pos[1] == "foreach" && pos[2] == "run" && pos[3] == "test":
		return true, "", true
	case kind == kindYarn && len(pos) == 3 && pos[0] == "workspaces" && pos[1] == "run" && pos[2] == "test":
		return true, "", true
	case kind == kindYarn && len(pos) == 3 && pos[0] == "workspace" && pos[2] == "test" && pos[1] != "":
		return false, pos[1], true
	case kind == kindYarn && len(pos) == 4 && pos[0] == "workspace" && pos[2] == "run" && pos[3] == "test" && pos[1] != "":
		return false, pos[1], true
	default:
		return false, "", false
	}
}

// shellWords splits a package.json script into words.
// A script that contains a shell operator is not a single node --test command.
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
