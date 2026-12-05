package javaselect

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MethodHashes returns sha256 hex of each method in src, keyed by method name.
// Constructors are "<init>". Static initializer blocks are "<clinit>" and
// instance initializer blocks are "<iinit>". Nested types are prefixed
// "$Inner." and extra top-level types "+Name.". Overloads of one name share a
// key: their spans are hashed in source order.
//
// The hashed span runs from the first token after annotations and modifiers
// (type parameters, return type, or constructor name) through the closing brace
// or semicolon. Comments and modifiers sit outside that span, so a visibility
// or annotation edit does not change the method hash.
//
// ok is false when the brace parse is not confident. Callers then fail closed.
func MethodHashes(src []byte) (map[string]string, bool) {
	pieces, ok := scanJava(src)
	if !ok {
		return nil, false
	}
	return hashPieces(src, pieces), true
}

type piece struct {
	key        string
	start, end int
}

func hashPieces(src []byte, pieces []piece) map[string]string {
	groups := map[string][]piece{}
	var order []string
	for _, p := range pieces {
		if _, seen := groups[p.key]; !seen {
			order = append(order, p.key)
		}
		groups[p.key] = append(groups[p.key], p)
	}
	out := make(map[string]string, len(order))
	for _, k := range order {
		h := sha256.New()
		for i, p := range groups[k] {
			if i > 0 {
				h.Write([]byte{0})
			}
			h.Write(src[p.start:p.end])
		}
		out[k] = hex.EncodeToString(h.Sum(nil))
	}
	return out
}

// sourceShape hashes src with every method span replaced by "{}".
// A body or signature edit keeps the shape; a field, modifier, annotation,
// superclass, or comment outside a method changes it.
func sourceShape(src []byte) (string, bool) {
	pieces, ok := scanJava(src)
	if !ok {
		return "", false
	}
	// pieces are in source order. Reject overlap.
	last := 0
	buf := make([]byte, 0, len(src))
	for _, p := range pieces {
		if p.start < last || p.end < p.start || p.end > len(src) {
			return "", false
		}
		buf = append(buf, src[last:p.start]...)
		buf = append(buf, '{', '}')
		last = p.end
	}
	buf = append(buf, src[last:]...)
	sum := sha256.Sum256(buf)
	return hex.EncodeToString(sum[:]), true
}

type tokKind int

const (
	tkIdent tokKind = iota
	tkSym
	tkEOF
)

type token struct {
	kind       tokKind
	val        string
	start, end int
}

func scanJava(src []byte) ([]piece, bool) {
	toks, ok := tokenize(src)
	if !ok {
		return nil, false
	}
	p := &jparser{src: src, toks: toks}
	pieces, ok := p.parseFile()
	if !ok || p.i != len(p.toks) {
		return nil, false
	}
	return pieces, true
}

func tokenize(src []byte) ([]token, bool) {
	if len(src) >= 3 && src[0] == 0xEF && src[1] == 0xBB && src[2] == 0xBF {
		src = src[3:]
	}
	var toks []token
	for i := 0; i < len(src); {
		r, w := utf8.DecodeRune(src[i:])
		if r == utf8.RuneError && w == 1 {
			return nil, false
		}
		if unicode.IsSpace(r) {
			i += w
			continue
		}
		if r == '/' && i+1 < len(src) && src[i+1] == '/' {
			i += 2
			for i < len(src) && src[i] != '\n' {
				i++
			}
			continue
		}
		if r == '/' && i+1 < len(src) && src[i+1] == '*' {
			i += 2
			closed := false
			for i+1 < len(src) {
				if src[i] == '*' && src[i+1] == '/' {
					i += 2
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, false
			}
			continue
		}
		if r == '"' && i+2 < len(src) && src[i+1] == '"' && src[i+2] == '"' {
			j, ok := skipTextBlock(src, i)
			if !ok {
				return nil, false
			}
			toks = append(toks, token{kind: tkSym, val: "string", start: i, end: j})
			i = j
			continue
		}
		if r == '"' || r == '\'' {
			j, ok := skipQuoted(src, i)
			if !ok {
				return nil, false
			}
			toks = append(toks, token{kind: tkSym, val: "string", start: i, end: j})
			i = j
			continue
		}
		if r == '\\' {
			// Unicode escapes outside literals are not scanned. Fail closed.
			return nil, false
		}
		if isIdentStart(r) {
			j := i + w
			for j < len(src) {
				rr, ww := utf8.DecodeRune(src[j:])
				if !isIdentCont(rr) {
					break
				}
				j += ww
			}
			toks = append(toks, token{kind: tkIdent, val: string(src[i:j]), start: i, end: j})
			i = j
			continue
		}
		if r >= '0' && r <= '9' {
			j := skipNumber(src, i)
			toks = append(toks, token{kind: tkSym, val: "num", start: i, end: j})
			i = j
			continue
		}
		// Multi-byte operators are one token so "." inside "..." is not three dots
		// the member scan has to ignore. Dots still split so qualified names work
		// when they are single.
		if op, n, ok := multiOp(src, i); ok {
			toks = append(toks, token{kind: tkSym, val: op, start: i, end: i + n})
			i += n
			continue
		}
		toks = append(toks, token{kind: tkSym, val: string(r), start: i, end: i + w})
		i += w
	}
	return toks, true
}

func multiOp(src []byte, i int) (string, int, bool) {
	rest := string(src[i:])
	// '>' stays a single token so List<List<String>> closes two generic arguments.
	// '>>' inside a method body is two tokens; brace matching does not care.
	for _, op := range []string{"<<=", "==", "!=", "<=", ">=", "&&", "||", "++", "--", "+=", "-=", "*=", "/=", "&=", "|=", "^=", "%=", "->", "::", "<<", "..."} {
		if strings.HasPrefix(rest, op) {
			return op, len(op), true
		}
	}
	return "", 0, false
}

func skipTextBlock(src []byte, i int) (int, bool) {
	i += 3
	for i+2 < len(src) {
		if src[i] == '\\' {
			i += 2
			continue
		}
		if src[i] == '"' && src[i+1] == '"' && src[i+2] == '"' {
			return i + 3, true
		}
		i++
	}
	return 0, false
}

func skipQuoted(src []byte, i int) (int, bool) {
	q := src[i]
	i++
	for i < len(src) {
		if src[i] == '\\' {
			if i+1 >= len(src) {
				return 0, false
			}
			i += 2
			continue
		}
		if src[i] == '\n' && q == '\'' {
			return 0, false
		}
		if src[i] == q {
			return i + 1, true
		}
		if src[i] == '\n' && q == '"' {
			return 0, false
		}
		i++
	}
	return 0, false
}

func skipNumber(src []byte, i int) int {
	j := i + 1
	for j < len(src) {
		c := src[j]
		switch c {
		case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9', '_', '.', 'x', 'X',
			'a', 'b', 'c', 'd', 'e', 'f', 'A', 'B', 'C', 'D', 'E', 'F',
			'l', 'L', 'p', 'P':
			j++
			if (c == 'e' || c == 'E' || c == 'p' || c == 'P') && j < len(src) && (src[j] == '+' || src[j] == '-') {
				j++
			}
		default:
			return j
		}
	}
	return j
}

func isIdentStart(r rune) bool {
	return r == '_' || r == '$' || unicode.IsLetter(r)
}

func isIdentCont(r rune) bool {
	return isIdentStart(r) || unicode.IsDigit(r)
}

type jparser struct {
	src  []byte
	toks []token
	i    int
}

func (p *jparser) eof() bool { return p.i >= len(p.toks) }

func (p *jparser) peek() token {
	if p.eof() {
		return token{kind: tkEOF, val: ""}
	}
	return p.toks[p.i]
}

func (p *jparser) next() token {
	t := p.peek()
	if !p.eof() {
		p.i++
	}
	return t
}

func (p *jparser) peekIdent(name string) bool {
	t := p.peek()
	return t.kind == tkIdent && t.val == name
}

func (p *jparser) peekSym(val string) bool {
	t := p.peek()
	return t.kind == tkSym && t.val == val
}

func (p *jparser) parseFile() ([]piece, bool) {
	if p.peekIdent("package") {
		p.next()
		if !p.skipUntilSemi() {
			return nil, false
		}
	}
	for p.peekIdent("import") {
		p.next()
		if !p.skipUntilSemi() {
			return nil, false
		}
	}
	var pieces []piece
	first := true
	for !p.eof() {
		frame := ""
		if !first {
			frame = "+"
		}
		if !p.parseType(frame, &pieces) {
			return nil, false
		}
		first = false
	}
	return pieces, true
}

func (p *jparser) skipUntilSemi() bool {
	paren := 0
	for !p.eof() {
		t := p.peek()
		if t.val == ";" && paren == 0 {
			p.next()
			return true
		}
		if t.val == "(" {
			paren++
		}
		if t.val == ")" {
			paren--
			if paren < 0 {
				return false
			}
		}
		p.next()
	}
	return false
}

func (p *jparser) parseType(frame string, pieces *[]piece) bool {
	start := p.i
	for {
		if p.peekSym("@") && !p.aheadIdent("interface") {
			if !p.skipAnnotation() {
				return false
			}
			continue
		}
		if isModifier(p.peek().val) || p.isNonSealed() {
			if p.isNonSealed() {
				p.next()
				p.next()
				p.next()
				continue
			}
			p.next()
			continue
		}
		break
	}
	kind := ""
	switch {
	case p.peekSym("@") && p.aheadIdent("interface"):
		p.next()
		p.next()
		kind = "annotation"
	case p.peekIdent("class") || p.peekIdent("interface") || p.peekIdent("enum") || p.peekIdent("record"):
		kind = p.peek().val
		p.next()
	default:
		p.i = start
		return false
	}
	if p.peek().kind != tkIdent {
		return false
	}
	simple := p.peek().val
	p.next()
	// frame is the parent marker. "" is the primary type, "+" a sibling
	// compilation unit, "$" a type nested in the primary, and any other value
	// is the parent binary suffix ("$Inner" or "+Helper").
	var my string
	switch frame {
	case "":
		my = ""
	case "+":
		my = "+" + simple
	case "$":
		my = "$" + simple
	default:
		my = frame + "$" + simple
	}
	if !p.skipUntilBody() {
		return false
	}
	if !p.peekSym("{") {
		return false
	}
	p.next()
	if kind == "enum" {
		if !p.parseEnumConstants() {
			return false
		}
	}
	if !p.parseMembers(simple, my, pieces) {
		return false
	}
	return true
}

func (p *jparser) aheadIdent(name string) bool {
	if p.i+1 >= len(p.toks) {
		return false
	}
	t := p.toks[p.i+1]
	return t.kind == tkIdent && t.val == name
}

func (p *jparser) isNonSealed() bool {
	if p.i+2 >= len(p.toks) {
		return false
	}
	a, b, c := p.toks[p.i], p.toks[p.i+1], p.toks[p.i+2]
	return a.kind == tkIdent && a.val == "non" && b.val == "-" && c.kind == tkIdent && c.val == "sealed"
}

func (p *jparser) skipAnnotation() bool {
	if !p.peekSym("@") {
		return false
	}
	p.next()
	if !p.skipQualName() {
		return false
	}
	if p.peekSym("(") {
		if !p.skipBalanced("(", ")") {
			return false
		}
	}
	return true
}

func (p *jparser) skipQualName() bool {
	if p.peek().kind != tkIdent {
		return false
	}
	p.next()
	for p.peekSym(".") {
		p.next()
		if p.peek().kind != tkIdent {
			return false
		}
		p.next()
	}
	return true
}

func (p *jparser) skipBalanced(open, close string) bool {
	if !p.peekSym(open) {
		return false
	}
	depth := 0
	for !p.eof() {
		v := p.peek().val
		p.next()
		switch v {
		case open:
			depth++
		case close:
			depth--
			if depth == 0 {
				return true
			}
		}
		if depth < 0 {
			return false
		}
	}
	return false
}

func (p *jparser) skipUntilBody() bool {
	paren, angle, brack := 0, 0, 0
	for !p.eof() {
		v := p.peek().val
		if v == "{" && paren == 0 && angle == 0 && brack == 0 {
			return true
		}
		switch v {
		case "(":
			paren++
		case ")":
			paren--
			if paren < 0 {
				return false
			}
		case "<":
			angle++
		case ">":
			angle--
			if angle < 0 {
				return false
			}
		case "[":
			brack++
		case "]":
			brack--
			if brack < 0 {
				return false
			}
		case ";":
			if paren == 0 && angle == 0 && brack == 0 {
				return false
			}
		}
		p.next()
	}
	return false
}

func (p *jparser) parseEnumConstants() bool {
	if p.peekSym(";") {
		p.next()
		return true
	}
	if p.peekSym("}") || !p.looksLikeEnumConstant() {
		return true
	}
	for {
		if p.peek().kind != tkIdent {
			return false
		}
		p.next()
		if p.peekSym("(") {
			if !p.skipBalanced("(", ")") {
				return false
			}
		}
		if p.peekSym("{") {
			// Methods inside an enum constant stay in the shape, so an edit
			// there selects every test that lists the file.
			if !p.skipBalanced("{", "}") {
				return false
			}
		}
		switch {
		case p.peekSym(","):
			p.next()
			continue
		case p.peekSym(";"):
			p.next()
			return true
		case p.peekSym("}"):
			return true
		default:
			return false
		}
	}
}

func (p *jparser) looksLikeEnumConstant() bool {
	t := p.peek()
	if t.kind != tkIdent || isModifier(t.val) || isTypeKeyword(t.val) {
		return false
	}
	if p.i+1 >= len(p.toks) {
		return false
	}
	n := p.toks[p.i+1].val
	switch n {
	case "(", "{", ",", ";", "}":
		return true
	default:
		return false
	}
}

func (p *jparser) parseMembers(classSimple, frame string, pieces *[]piece) bool {
	for !p.peekSym("}") {
		if p.eof() {
			return false
		}
		if p.peekSym(";") {
			p.next()
			continue
		}
		before := p.i
		if !p.parseMember(classSimple, frame, pieces) {
			return false
		}
		if p.i <= before {
			return false
		}
	}
	p.next() // closing brace of the type
	return true
}

func (p *jparser) parseMember(classSimple, frame string, pieces *[]piece) bool {
	memberStart := p.i
	for {
		if p.peekSym("@") && !p.aheadIdent("interface") {
			if !p.skipAnnotation() {
				return false
			}
			continue
		}
		if p.isNonSealed() {
			p.next()
			p.next()
			p.next()
			continue
		}
		if isModifier(p.peek().val) {
			p.next()
			continue
		}
		break
	}
	if p.peekIdent("class") || p.peekIdent("interface") || p.peekIdent("enum") || p.peekIdent("record") || (p.peekSym("@") && p.aheadIdent("interface")) {
		p.i = memberStart
		return p.parseType(nestedParent(frame), pieces)
	}
	if p.peekSym("{") {
		// Initializer. The static keyword was consumed as a modifier, so the
		// key is chosen by whether that modifier was present.
		key := "<iinit>"
		// Walk modifiers between memberStart and here.
		if p.sawStatic(memberStart, p.i) {
			key = "<clinit>"
		}
		startTok := p.peek()
		end, ok := p.consumeBrace()
		if !ok {
			return false
		}
		*pieces = append(*pieces, piece{key: joinKey(frame, key), start: startTok.start, end: end})
		return true
	}

	declStart := p.i
	if p.eof() {
		return false
	}
	paren, angle, brack := 0, 0, 0
	decision := ""
	decisionAt := -1
	for !p.eof() {
		t := p.peek()
		if paren == 0 && angle == 0 && brack == 0 {
			switch t.val {
			case "(", "=", ";", "{", ",":
				decision = t.val
				decisionAt = p.i
				goto decided
			}
		}
		switch t.val {
		case "(":
			paren++
		case ")":
			paren--
			if paren < 0 {
				return false
			}
		case "<":
			angle++
		case ">":
			angle--
			if angle < 0 {
				return false
			}
		case "[":
			brack++
		case "]":
			brack--
			if brack < 0 {
				return false
			}
		}
		p.next()
	}
	return false

decided:
	switch decision {
	case "=", ";", ",":
		p.i = declStart
		return p.skipField()
	case "{":
		if !p.compactCtor(declStart, decisionAt, classSimple) {
			return false
		}
		start := p.toks[declStart].start
		p.i = decisionAt
		end, ok := p.consumeBrace()
		if !ok {
			return false
		}
		*pieces = append(*pieces, piece{key: joinKey(frame, "<init>"), start: start, end: end})
		return true
	case "(":
		name, ok := identBefore(p.toks, decisionAt)
		if !ok {
			return false
		}
		key := name
		if p.isConstructor(declStart, decisionAt, classSimple) {
			key = "<init>"
		}
		start := p.toks[declStart].start
		p.i = decisionAt
		if !p.skipBalanced("(", ")") {
			return false
		}
		if p.peekIdent("throws") {
			p.next()
			for !p.eof() && !p.peekSym("{") && !p.peekSym(";") && !p.peekIdent("default") {
				p.next()
			}
		}
		var end int
		switch {
		case p.peekSym("{"):
			var ok bool
			end, ok = p.consumeBrace()
			if !ok {
				return false
			}
		case p.peekIdent("default"):
			var ok bool
			end, ok = p.skipToSemi()
			if !ok {
				return false
			}
		case p.peekSym(";"):
			end = p.peek().end
			p.next()
		default:
			return false
		}
		*pieces = append(*pieces, piece{key: joinKey(frame, key), start: start, end: end})
		return true
	default:
		return false
	}
}

func (p *jparser) sawStatic(from, to int) bool {
	for i := from; i < to && i < len(p.toks); i++ {
		if p.toks[i].kind == tkIdent && p.toks[i].val == "static" {
			return true
		}
	}
	return false
}

func (p *jparser) compactCtor(declStart, braceAt int, classSimple string) bool {
	i := declStart
	if i < braceAt && p.toks[i].val == "<" {
		depth := 0
		for i < braceAt {
			if p.toks[i].val == "<" {
				depth++
			}
			if p.toks[i].val == ">" {
				depth--
				if depth == 0 {
					i++
					break
				}
			}
			i++
		}
	}
	if i >= braceAt || p.toks[i].kind != tkIdent || p.toks[i].val != classSimple {
		return false
	}
	return i+1 == braceAt
}

func (p *jparser) isConstructor(declStart, parenIdx int, classSimple string) bool {
	return p.compactCtor(declStart, parenIdx, classSimple)
}

func identBefore(toks []token, idx int) (string, bool) {
	if idx <= 0 || idx > len(toks) {
		return "", false
	}
	t := toks[idx-1]
	if t.kind != tkIdent {
		return "", false
	}
	return t.val, true
}

func (p *jparser) consumeBrace() (int, bool) {
	if !p.peekSym("{") {
		return 0, false
	}
	depth := 0
	for !p.eof() {
		t := p.next()
		if t.val == "{" {
			depth++
		}
		if t.val == "}" {
			depth--
			if depth == 0 {
				return t.end, true
			}
		}
	}
	return 0, false
}

func (p *jparser) skipToSemi() (int, bool) {
	paren, brace, brack := 0, 0, 0
	for !p.eof() {
		t := p.next()
		switch t.val {
		case "(":
			paren++
		case ")":
			paren--
		case "{":
			brace++
		case "}":
			brace--
		case "[":
			brack++
		case "]":
			brack--
		case ";":
			if paren == 0 && brace == 0 && brack == 0 {
				return t.end, true
			}
		}
		if paren < 0 || brace < 0 || brack < 0 {
			return 0, false
		}
	}
	return 0, false
}

func (p *jparser) skipField() bool {
	paren, brace, brack, angle := 0, 0, 0, 0
	for !p.eof() {
		t := p.next()
		if t.val == ";" && paren == 0 && brace == 0 && brack == 0 && angle == 0 {
			return true
		}
		switch t.val {
		case "(":
			paren++
		case ")":
			paren--
		case "{":
			brace++
		case "}":
			brace--
		case "[":
			brack++
		case "]":
			brack--
		case "<":
			if paren == 0 && brace == 0 {
				angle++
			}
		case ">":
			if paren == 0 && brace == 0 && angle > 0 {
				angle--
			}
		}
		if paren < 0 || brace < 0 || brack < 0 {
			return false
		}
	}
	return false
}

// nestedParent is the frame passed to a type declared inside a type whose
// method prefix is my. The child parse appends its own simple name.
func nestedParent(my string) string {
	if my == "" {
		return "$"
	}
	return my
}

func joinKey(frame, name string) string {
	if frame == "" {
		return name
	}
	return frame + "." + name
}

func isModifier(s string) bool {
	switch s {
	case "public", "protected", "private", "static", "final", "abstract",
		"native", "synchronized", "transient", "volatile", "default",
		"strictfp", "sealed", "transitive":
		return true
	default:
		return false
	}
}

func isTypeKeyword(s string) bool {
	switch s {
	case "class", "interface", "enum", "record":
		return true
	default:
		return false
	}
}
