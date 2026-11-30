package golang

import (
	"path/filepath"
	"strings"
)

// flagKind is how a go test flag takes its argument.
type flagKind int

const (
	flagBool flagKind = iota
	flagValue
)

// flagClass says whether go list must see the flag to choose the same packages.
type flagClass int

const (
	classBuild flagClass = iota
	classTest
	// classBlock means the flag writes one shared output or does not run tests.
	// Splitting would clobber that output, so the command stays whole.
	classBlock
)

type flagSpec struct {
	kind  flagKind
	class flagClass
}

// knownFlags is the go test / build flag set through Go 1.27.
// An unknown flag refuses the split: guessing whether it changes the package
// list or consumes the next argument could drop a package.
var knownFlags = map[string]flagSpec{
	// Build flags. go list accepts these.
	"a":             {flagBool, classBuild},
	"n":             {flagBool, classBuild},
	"race":          {flagBool, classBuild},
	"msan":          {flagBool, classBuild},
	"asan":          {flagBool, classBuild},
	"cover":         {flagBool, classBuild},
	"v":             {flagBool, classBuild},
	"work":          {flagBool, classBuild},
	"x":             {flagBool, classBuild},
	"linkshared":    {flagBool, classBuild},
	"modcacherw":    {flagBool, classBuild},
	"trimpath":      {flagBool, classBuild},
	"p":             {flagValue, classBuild},
	"covermode":     {flagValue, classBuild},
	"coverpkg":      {flagValue, classBuild},
	"asmflags":      {flagValue, classBuild},
	"buildmode":     {flagValue, classBuild},
	"buildvcs":      {flagValue, classBuild},
	"compiler":      {flagValue, classBuild},
	"gccgoflags":    {flagValue, classBuild},
	"gcflags":       {flagValue, classBuild},
	"installsuffix": {flagValue, classBuild},
	"ldflags":       {flagValue, classBuild},
	"mod":           {flagValue, classBuild},
	"modfile":       {flagValue, classBuild},
	"overlay":       {flagValue, classBuild},
	"pgo":           {flagValue, classBuild},
	"pkgdir":        {flagValue, classBuild},
	"tags":          {flagValue, classBuild},
	"toolexec":      {flagValue, classBuild},

	// Test flags. They stay on each expanded command and are not passed to go list.
	"json":                 {flagBool, classTest},
	"benchmem":             {flagBool, classTest},
	"failfast":             {flagBool, classTest},
	"fullpath":             {flagBool, classTest},
	"short":                {flagBool, classTest},
	"paniconexit0":         {flagBool, classTest},
	"artifacts":            {flagBool, classTest},
	"exec":                 {flagValue, classTest},
	"bench":                {flagValue, classTest},
	"benchtime":            {flagValue, classTest},
	"count":                {flagValue, classTest},
	"cpu":                  {flagValue, classTest},
	"fuzz":                 {flagValue, classTest},
	"fuzztime":             {flagValue, classTest},
	"fuzzminimizetime":     {flagValue, classTest},
	"list":                 {flagValue, classTest},
	"outputdir":            {flagValue, classTest},
	"parallel":             {flagValue, classTest},
	"run":                  {flagValue, classTest},
	"shuffle":              {flagValue, classTest},
	"skip":                 {flagValue, classTest},
	"testlogfile":          {flagValue, classTest},
	"timeout":              {flagValue, classTest},
	"vet":                  {flagValue, classTest},
	"blockprofilerate":     {flagValue, classTest},
	"memprofilerate":       {flagValue, classTest},
	"mutexprofilefraction": {flagValue, classTest},

	// One output path shared by every package, or compile-only.
	"c":            {flagBool, classBlock},
	"o":            {flagValue, classBlock},
	"coverprofile": {flagValue, classBlock},
	"cpuprofile":   {flagValue, classBlock},
	"memprofile":   {flagValue, classBlock},
	"blockprofile": {flagValue, classBlock},
	"mutexprofile": {flagValue, classBlock},
	"trace":        {flagValue, classBlock},
}

// TestCmd is a parsed `go test` invocation.
type TestCmd struct {
	GoBin      string
	Leading    []string // flags before the test verb, such as -C dir
	Flags      []string // build and test flags, in the order they appeared
	BuildFlags []string // subset of Flags that selects packages
	Patterns   []string
	BinaryArgs []string // arguments after -args
	HasCount   bool
	SawArgs    bool
	Block      bool
}

// ParseTest reports whether argv is a go test command this package can split.
// ok is false for other programs, unknown flags, and commands that are not `go test`.
func ParseTest(argv []string) (TestCmd, bool) {
	if len(argv) < 2 {
		return TestCmd{}, false
	}
	base := filepath.Base(argv[0])
	if base != "go" {
		return TestCmd{}, false
	}
	p := TestCmd{GoBin: argv[0]}
	i := 1
	if i < len(argv) && (argv[i] == "-C" || strings.HasPrefix(argv[i], "-C=")) {
		if argv[i] == "-C" {
			if i+1 >= len(argv) {
				return TestCmd{}, false
			}
			p.Leading = []string{"-C", argv[i+1]}
			i += 2
		} else {
			p.Leading = []string{argv[i]}
			i++
		}
	}
	if i >= len(argv) || argv[i] != "test" {
		return TestCmd{}, false
	}
	i++
	for i < len(argv) {
		a := argv[i]
		if a == "-args" {
			p.SawArgs = true
			p.BinaryArgs = append([]string(nil), argv[i+1:]...)
			return p, true
		}
		if a == "--" {
			for _, rest := range argv[i+1:] {
				if strings.HasPrefix(rest, "-") {
					return TestCmd{}, false
				}
				if strings.HasSuffix(rest, ".go") {
					return TestCmd{}, false
				}
				p.Patterns = append(p.Patterns, rest)
			}
			return p, true
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name, hasVal := splitFlag(a)
			spec, ok := knownFlags[name]
			if !ok {
				return TestCmd{}, false
			}
			if spec.class == classBlock {
				p.Block = true
			}
			if name == "count" {
				p.HasCount = true
			}
			if hasVal || spec.kind == flagBool {
				p.Flags = append(p.Flags, a)
				if spec.class == classBuild {
					p.BuildFlags = append(p.BuildFlags, a)
				}
				i++
				continue
			}
			if i+1 >= len(argv) {
				return TestCmd{}, false
			}
			p.Flags = append(p.Flags, a, argv[i+1])
			if spec.class == classBuild {
				p.BuildFlags = append(p.BuildFlags, a, argv[i+1])
			}
			i += 2
			continue
		}
		if strings.HasSuffix(a, ".go") {
			return TestCmd{}, false
		}
		p.Patterns = append(p.Patterns, a)
		i++
	}
	return p, true
}

func splitFlag(a string) (name string, hasVal bool) {
	a = strings.TrimPrefix(a, "-")
	name, _, hasVal = strings.Cut(a, "=")
	return name, hasVal
}

// multiPackage reports whether the patterns can select more than one package.
// A single directory or import path is one package; `./...` and two paths are not.
func multiPackage(patterns []string) bool {
	if len(patterns) >= 2 {
		return true
	}
	return len(patterns) == 1 && strings.Contains(patterns[0], "...")
}
