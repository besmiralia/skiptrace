package javaselect

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/besmiralia/skiptrace/internal/model"
)

// Slice splits a traced test command into one Deps per test method.
//
// Sentinel opens are paths containing "/.skiptrace/probe/" whose file name is
// "<fqcn>__<method>.start" or ".end", sanitized to [A-Za-z0-9_.$-]. Events are
// in syscall order. A start before the previous end, a mismatched end, an
// unclosed window, a malformed sentinel, or no sentinel at all returns
// failClosed: the caller runs every test.
//
// Opens before the first start are the compiler and are not dependencies.
// A class file opened inside a window under a directory named "classes" or
// "test-classes" contributes the Java sources it maps to, plus constant-pool
// refs and access flags when that mapping finds a source. The SourceFile
// attribute is parsed and ignored when it disagrees. Resource opens inside the
// repo, outside target/, build/, and .skiptrace/, are dependencies. Jars and
// class files outside the repo are not.
func Slice(repoRoot string, events []model.Event) (map[TestID]Deps, bool) {
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return nil, true
	}
	root = filepath.Clean(root)
	accs := map[TestID]*acc{}
	var (
		active   TestID
		inTest   bool
		sawStart bool
	)
	for _, ev := range events {
		if ev.Kind != "open" || ev.Path == "" {
			continue
		}
		if probe, kind, id, valid := classifyProbe(ev.Path); probe {
			if !valid {
				return nil, true
			}
			switch kind {
			case "":
				// Another file under the probe directory. It is not a dependency.
				continue
			case "start":
				if inTest {
					return nil, true
				}
				inTest = true
				active = id
				sawStart = true
				if accs[id] == nil {
					accs[id] = newAcc()
				}
			case "end":
				if !inTest || id != active {
					return nil, true
				}
				inTest = false
			}
			continue
		}
		if !inTest {
			continue
		}
		if err := accs[active].observe(root, ev.Path); err != nil {
			return nil, true
		}
	}
	if inTest || !sawStart {
		return nil, true
	}
	out := make(map[TestID]Deps, len(accs))
	for id, a := range accs {
		out[id] = a.deps()
	}
	return out, false
}

// AttachSources reads each dependency and stores method hashes, file digests,
// and the blanked-method shape. A Java file that does not parse sets Unparsed
// and is returned as an error so the caller can fail closed. Digests and Shape
// are what Decide compares against now.
func AttachSources(repoRoot string, deps map[TestID]Deps) error {
	if len(deps) == 0 {
		return nil
	}
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return err
	}
	var first error
	note := func(e error) {
		if first == nil && e != nil {
			first = e
		}
	}
	for id, d := range deps {
		if d.SourceMethods == nil {
			d.SourceMethods = map[string]string{}
		}
		if d.Digests == nil {
			d.Digests = map[string]string{}
		}
		if d.Shape == nil {
			d.Shape = map[string]string{}
		}
		for _, rel := range d.Sources {
			rel = normRel(rel)
			if rel == "" {
				d.Unparsed = true
				note(fmt.Errorf("select: empty dependency path"))
				continue
			}
			b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
			if err != nil {
				d.Unparsed = true
				note(err)
				continue
			}
			d.Digests[rel] = shaHex(b)
			if !strings.HasSuffix(rel, ".java") {
				continue
			}
			methods, ok := bindMethods(rel, b)
			shape, sok := sourceShape(b)
			if !ok || !sok {
				d.Unparsed = true
				note(fmt.Errorf("select: cannot parse %s", rel))
				continue
			}
			d.Shape[rel] = shape
			for k, v := range methods {
				if prev, exists := d.SourceMethods[k]; exists && prev != v {
					d.Unparsed = true
					note(fmt.Errorf("select: conflicting method hash for %s", k))
					continue
				}
				d.SourceMethods[k] = v
			}
		}
		deps[id] = d
	}
	return first
}

// Decide compares recorded dependencies with the current tree. now returns the
// sha256 hex of a repo-relative file, or an error when the file is gone.
// Java sources whose digest changed are parsed again. A private or static
// method whose hash changed selects a test only when that test's constant pool
// references it, unless the test is reflective. Anything else — a non-Java
// file, a field, an initializer, a modifier, an annotation, a missing flag, or
// a parse failure — selects every test that lists the file.
//
// An empty selection is Decision{}. When every recorded test is selected, All
// is true and Tests is empty so the caller runs the original argv.
func Decide(repoRoot string, recorded map[TestID]Deps, now func(relPath string) (string, error)) Decision {
	if len(recorded) == 0 {
		return Decision{}
	}
	if now == nil {
		return Decision{All: true}
	}
	root, err := filepath.Abs(repoRoot)
	if err != nil {
		return Decision{All: true}
	}
	files := map[string]struct{}{}
	for _, d := range recorded {
		for _, s := range d.Sources {
			if rel := normRel(s); rel != "" {
				files[rel] = struct{}{}
			}
		}
	}
	list := make([]string, 0, len(files))
	for f := range files {
		list = append(list, f)
	}
	sort.Strings(list)

	selected := map[TestID]struct{}{}
	flags := mergedFlags(recorded)
	for _, file := range list {
		listing := testsListing(recorded, file)
		if len(listing) == 0 {
			continue
		}
		cur, err := now(file)
		if err != nil {
			addIDs(selected, listing)
			continue
		}
		old, hasOld, conflict := digestOf(recorded, listing, file)
		if conflict {
			addIDs(selected, listing)
			continue
		}
		if hasOld && normHash(old) == normHash(cur) {
			continue
		}
		if !strings.HasSuffix(file, ".java") {
			// A missing digest cannot be compared with now. Fail closed.
			addIDs(selected, listing)
			continue
		}
		if anyUnparsed(recorded, listing) {
			addIDs(selected, listing)
			continue
		}
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if err != nil {
			addIDs(selected, listing)
			continue
		}
		newMethods, ok := bindMethods(file, src)
		newShape, sok := sourceShape(src)
		if !ok || !sok {
			addIDs(selected, listing)
			continue
		}
		oldShape, hasShape, shapeConflict := shapeOf(recorded, listing, file)
		if shapeConflict || (hasShape && oldShape != newShape) {
			addIDs(selected, listing)
			continue
		}
		oldMethods, consistent := methodsFor(recorded, listing, file, src)
		if !consistent {
			addIDs(selected, listing)
			continue
		}
		diff := methodDiff(oldMethods, newMethods, file, src)
		if len(diff) == 0 {
			// Method hashes match. A stored shape that also matches means the
			// edit was not structural. A recorded digest that differs, with no
			// shape to explain it, is a field, annotation, or other non-method
			// edit and selects every test that lists the file. No recorded
			// digest and no shape means the caller supplied method hashes only;
			// matching hashes are treated as unchanged.
			if hasOld && !hasShape {
				addIDs(selected, listing)
			}
			continue
		}
		applyMethodDiff(recorded, listing, diff, flags, selected)
	}
	return decisionFrom(recorded, selected)
}

func decisionFrom(recorded map[TestID]Deps, selected map[TestID]struct{}) Decision {
	if len(selected) == 0 {
		return Decision{}
	}
	if len(selected) == len(recorded) {
		all := true
		for id := range recorded {
			if _, ok := selected[id]; !ok {
				all = false
				break
			}
		}
		if all {
			return Decision{All: true}
		}
	}
	out := make([]TestID, 0, len(selected))
	for id := range selected {
		if _, ok := recorded[id]; !ok {
			continue
		}
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Class != out[j].Class {
			return out[i].Class < out[j].Class
		}
		return out[i].Method < out[j].Method
	})
	return Decision{Tests: out}
}

type methodChange struct {
	class string
	name  string
}

func applyMethodDiff(recorded map[TestID]Deps, listing []TestID, diff []string, flags map[string]uint16, selected map[TestID]struct{}) {
	var fine []methodChange
	for _, key := range diff {
		class, name, ok := splitMethodKey(key)
		if !ok || name == "<clinit>" || name == "<iinit>" {
			addIDs(selected, listing)
			return
		}
		fl, present := flags[key]
		if !present || !fineGrained(fl) {
			addIDs(selected, listing)
			return
		}
		fine = append(fine, methodChange{class: class, name: name})
	}
	for _, id := range listing {
		d := recorded[id]
		if d.Reflective {
			selected[id] = struct{}{}
			continue
		}
		if refsMethod(d.Methods, fine) {
			selected[id] = struct{}{}
		}
	}
}

func refsMethod(refs []MethodRef, changes []methodChange) bool {
	for _, c := range changes {
		owner := strings.ReplaceAll(c.class, ".", "/")
		for _, r := range refs {
			if r.Owner == owner && r.Name == c.name {
				return true
			}
		}
	}
	return false
}

func methodDiff(old, new map[string]string, file string, src []byte) []string {
	primary, _ := fqcnOf(file, src)
	classes := map[string]bool{}
	if primary != "" {
		classes[primary] = true
	}
	for k := range new {
		if cls, _, ok := splitMethodKey(k); ok {
			classes[cls] = true
		}
	}
	belong := func(key string) bool {
		cls, _, ok := splitMethodKey(key)
		if !ok {
			return false
		}
		if classes[cls] {
			return true
		}
		return primary != "" && (cls == primary || strings.HasPrefix(cls, primary+"$"))
	}
	seen := map[string]bool{}
	var diff []string
	for k, nh := range new {
		if !belong(k) {
			continue
		}
		oh, exists := old[k]
		if !exists || oh != nh {
			diff = append(diff, k)
			seen[k] = true
		}
	}
	for k := range old {
		if !belong(k) || seen[k] {
			continue
		}
		if _, exists := new[k]; !exists {
			diff = append(diff, k)
		}
	}
	sort.Strings(diff)
	return diff
}

func methodsFor(recorded map[TestID]Deps, listing []TestID, file string, src []byte) (map[string]string, bool) {
	primary, _ := fqcnOf(file, src)
	out := map[string]string{}
	for _, id := range listing {
		for k, v := range recorded[id].SourceMethods {
			cls, _, ok := splitMethodKey(k)
			if !ok {
				continue
			}
			if primary != "" && cls != primary && !strings.HasPrefix(cls, primary+"$") && !sameFileClass(cls, primary) {
				// Keep keys Decide will attribute via classes in the new parse.
				// Sibling classes in this file are included when their package
				// matches and the key was stored from this path's bind. They
				// share the package of primary. A different top-level class in
				// the same file has the same package and a different simple name.
				if !samePackage(cls, primary) {
					continue
				}
			}
			if prev, exists := out[k]; exists && prev != v {
				return nil, false
			}
			out[k] = v
		}
	}
	return out, true
}

func samePackage(a, b string) bool {
	ap, _ := splitClass(a)
	bp, _ := splitClass(b)
	return ap == bp
}

func sameFileClass(cls, primary string) bool {
	return cls == primary || strings.HasPrefix(cls, primary+"$")
}

func anyUnparsed(recorded map[TestID]Deps, listing []TestID) bool {
	for _, id := range listing {
		if recorded[id].Unparsed {
			return true
		}
	}
	return false
}

func digestOf(recorded map[TestID]Deps, listing []TestID, file string) (string, bool, bool) {
	return metaOf(recorded, listing, file, func(d Deps) map[string]string { return d.Digests })
}

func shapeOf(recorded map[TestID]Deps, listing []TestID, file string) (string, bool, bool) {
	return metaOf(recorded, listing, file, func(d Deps) map[string]string { return d.Shape })
}

func metaOf(recorded map[TestID]Deps, listing []TestID, file string, pick func(Deps) map[string]string) (string, bool, bool) {
	var got string
	seen := false
	for _, id := range listing {
		m := pick(recorded[id])
		if m == nil {
			continue
		}
		v, ok := m[file]
		if !ok {
			continue
		}
		if !seen {
			got = v
			seen = true
			continue
		}
		if normHash(got) != normHash(v) {
			return "", false, true
		}
	}
	return got, seen, false
}

func testsListing(recorded map[TestID]Deps, file string) []TestID {
	var out []TestID
	for id, d := range recorded {
		for _, s := range d.Sources {
			if normRel(s) == file {
				out = append(out, id)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Class != out[j].Class {
			return out[i].Class < out[j].Class
		}
		return out[i].Method < out[j].Method
	})
	return out
}

func mergedFlags(recorded map[TestID]Deps) map[string]uint16 {
	out := map[string]uint16{}
	for _, d := range recorded {
		for k, f := range d.MethodFlags {
			if prev, ok := out[k]; ok {
				out[k] = widerFlags(prev, f)
			} else {
				out[k] = f
			}
		}
	}
	return out
}

func addIDs(dst map[TestID]struct{}, ids []TestID) {
	for _, id := range ids {
		dst[id] = struct{}{}
	}
}

func normRel(p string) string {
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

func normHash(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	s = strings.TrimPrefix(s, "sha256:")
	return s
}

func shaHex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func bindMethods(rel string, src []byte) (map[string]string, bool) {
	raw, ok := MethodHashes(src)
	if !ok {
		return nil, false
	}
	fqcn, ok := fqcnOf(rel, src)
	if !ok {
		return nil, false
	}
	pkg, primary := splitClass(fqcn)
	if primary == "" {
		return nil, false
	}
	out := make(map[string]string, len(raw))
	for k, h := range raw {
		q := qualify(pkg, primary, k)
		if q == "" {
			return nil, false
		}
		if _, exists := out[q]; exists {
			return nil, false
		}
		out[q] = h
	}
	return out, true
}

func fqcnOf(rel string, src []byte) (string, bool) {
	simple := strings.TrimSuffix(filepath.Base(filepath.FromSlash(rel)), ".java")
	if simple == "" {
		return "", false
	}
	pkg, ok := declaredPackage(src)
	if !ok {
		return "", false
	}
	if pkg == "" {
		return simple, true
	}
	return pkg + "." + simple, true
}

func declaredPackage(src []byte) (string, bool) {
	toks, ok := tokenize(src)
	if !ok {
		return "", false
	}
	if len(toks) == 0 || toks[0].kind != tkIdent || toks[0].val != "package" {
		return "", true
	}
	var parts []string
	for i := 1; i < len(toks); i++ {
		t := toks[i]
		if t.val == ";" {
			if len(parts) == 0 {
				return "", false
			}
			return strings.Join(parts, "."), true
		}
		if t.kind == tkIdent {
			parts = append(parts, t.val)
			continue
		}
		if t.val == "." {
			continue
		}
		return "", false
	}
	return "", false
}

func splitClass(fqcn string) (pkg, name string) {
	i := strings.LastIndex(fqcn, ".")
	if i < 0 {
		return "", fqcn
	}
	return fqcn[:i], fqcn[i+1:]
}

func splitMethodKey(key string) (class, method string, ok bool) {
	i := strings.LastIndex(key, ".")
	if i <= 0 || i == len(key)-1 {
		return "", "", false
	}
	return key[:i], key[i+1:], true
}

// qualify turns a MethodHashes key into "pkg.Class.method".
// Nested keys look like "$Inner.method"; sibling top-level keys look like
// "+Helper.method".
func qualify(pkg, primary, key string) string {
	method := key
	head := ""
	if i := strings.LastIndex(key, "."); i >= 0 {
		head = key[:i]
		method = key[i+1:]
	}
	if method == "" {
		return ""
	}
	var class string
	switch {
	case head == "":
		class = primary
	case strings.HasPrefix(head, "$"):
		class = primary + head
	case strings.HasPrefix(head, "+"):
		class = strings.TrimPrefix(head, "+")
	default:
		return ""
	}
	if class == "" {
		return ""
	}
	if pkg == "" {
		return class + "." + method
	}
	return pkg + "." + class + "." + method
}

type acc struct {
	sources    map[string]struct{}
	refs       map[MethodRef]struct{}
	flags      map[string]uint16
	reflective bool
}

func newAcc() *acc {
	return &acc{
		sources: map[string]struct{}{},
		refs:    map[MethodRef]struct{}{},
		flags:   map[string]uint16{},
	}
}

func (a *acc) deps() Deps {
	sources := make([]string, 0, len(a.sources))
	for s := range a.sources {
		sources = append(sources, s)
	}
	sort.Strings(sources)
	methods := make([]MethodRef, 0, len(a.refs))
	for r := range a.refs {
		methods = append(methods, r)
	}
	sort.Slice(methods, func(i, j int) bool {
		if methods[i].Owner != methods[j].Owner {
			return methods[i].Owner < methods[j].Owner
		}
		if methods[i].Name != methods[j].Name {
			return methods[i].Name < methods[j].Name
		}
		return methods[i].Desc < methods[j].Desc
	})
	if a.flags == nil {
		a.flags = map[string]uint16{}
	}
	return Deps{
		Sources:     sources,
		Methods:     methods,
		Reflective:  a.reflective,
		MethodFlags: a.flags,
	}
}

func (a *acc) observe(root, eventPath string) error {
	abs := eventAbs(root, eventPath)
	if strings.HasSuffix(filepath.ToSlash(abs), ".class") {
		return a.noteClass(root, abs)
	}
	rel, inside := repoRel(root, abs)
	if !inside || underIgnored(rel) || isDir(abs) {
		return nil
	}
	a.sources[rel] = struct{}{}
	return nil
}

func (a *acc) noteClass(root, abs string) error {
	_, inside := repoRel(root, abs)
	var mapped []string
	if inside {
		mapped = mapClassSources(root, abs)
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		if len(mapped) > 0 {
			return err
		}
		a.reflective = true
		return nil
	}
	info, perr := parseClass(b)
	if perr != nil {
		if len(mapped) > 0 {
			return perr
		}
		a.reflective = true
		return nil
	}
	if info.reflective {
		a.reflective = true
	}
	// SourceFile is parsed so a truncated attribute fails the class. The
	// directory mapping stays authoritative when the attribute names another file.
	_ = info.sourceFile
	if len(mapped) == 0 {
		return nil
	}
	for _, s := range mapped {
		a.sources[s] = struct{}{}
	}
	for _, r := range info.refs {
		a.refs[r] = struct{}{}
	}
	for k, f := range info.flags {
		if prev, ok := a.flags[k]; ok {
			a.flags[k] = widerFlags(prev, f)
		} else {
			a.flags[k] = f
		}
	}
	return nil
}

func mapClassSources(repoRoot, classAbs string) []string {
	rel, ok := repoRel(repoRoot, classAbs)
	if !ok || !strings.HasSuffix(rel, ".class") {
		return nil
	}
	parts := strings.Split(rel, "/")
	idx := -1
	for i, part := range parts {
		if part == "classes" || part == "test-classes" {
			idx = i
		}
	}
	if idx < 0 || idx == len(parts)-1 {
		return nil
	}
	after := stripLangPrefix(strings.Join(parts[idx+1:], "/"))
	if !strings.HasSuffix(after, ".class") {
		return nil
	}
	rels := classJavaRels(after)
	prefix := parts[:idx]
	seen := map[string]bool{}
	var found []string
	for n := len(prefix); n >= 0; n-- {
		base := strings.Join(prefix[:n], "/")
		for _, jr := range rels {
			for _, root := range []string{"src/main/java", "src/test/java", ""} {
				relCand := joinRel(base, root, jr)
				relCand = normRel(relCand)
				if relCand == "" || seen[relCand] {
					continue
				}
				abs := filepath.Join(repoRoot, filepath.FromSlash(relCand))
				st, err := os.Stat(abs)
				if err != nil || !st.Mode().IsRegular() {
					continue
				}
				seen[relCand] = true
				found = append(found, relCand)
			}
		}
	}
	sort.Strings(found)
	return found
}

func joinRel(base, root, jr string) string {
	var parts []string
	if base != "" {
		parts = append(parts, base)
	}
	if root != "" {
		parts = append(parts, root)
	}
	parts = append(parts, jr)
	return strings.Join(parts, "/")
}

func stripLangPrefix(after string) string {
	for _, p := range []string{
		"java/main/", "java/test/",
		"kotlin/main/", "kotlin/test/",
		"scala/main/", "scala/test/",
	} {
		if strings.HasPrefix(after, p) {
			return strings.TrimPrefix(after, p)
		}
	}
	return after
}

func classJavaRels(classRel string) []string {
	base := strings.TrimSuffix(classRel, ".class")
	var out []string
	cur := base
	for {
		out = append(out, cur+".java")
		slash := strings.LastIndex(cur, "/")
		dollar := strings.LastIndex(cur, "$")
		if dollar < 0 || dollar < slash {
			break
		}
		cur = cur[:dollar]
	}
	return out
}

func classifyProbe(eventPath string) (probe bool, kind string, id TestID, valid bool) {
	slash := filepath.ToSlash(eventPath)
	if !strings.Contains("/"+strings.TrimPrefix(slash, "/"), "/.skiptrace/probe/") {
		return false, "", TestID{}, false
	}
	base := slash
	if i := strings.LastIndex(slash, "/"); i >= 0 {
		base = slash[i+1:]
	}
	switch {
	case strings.HasSuffix(base, ".start"):
		kind = "start"
		base = strings.TrimSuffix(base, ".start")
	case strings.HasSuffix(base, ".end"):
		kind = "end"
		base = strings.TrimSuffix(base, ".end")
	default:
		return true, "", TestID{}, true
	}
	if !validProbeName(base) {
		return true, kind, TestID{}, false
	}
	class, method, ok := strings.Cut(base, "__")
	if !ok || class == "" || method == "" {
		return true, kind, TestID{}, false
	}
	return true, kind, TestID{Class: class, Method: method}, true
}

func validProbeName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '_' || c == '.' || c == '$' || c == '-':
		default:
			return false
		}
	}
	return true
}

func eventAbs(root, p string) string {
	p = filepath.Clean(p)
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Clean(filepath.Join(root, p))
}

func repoRel(root, abs string) (string, bool) {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "", false
	}
	rel = normRel(filepath.ToSlash(rel))
	if rel == "" {
		return "", false
	}
	return rel, true
}

func underIgnored(rel string) bool {
	for _, p := range strings.Split(rel, "/") {
		switch p {
		case "target", "build", ".skiptrace":
			return true
		}
	}
	return false
}

func isDir(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.IsDir()
}
