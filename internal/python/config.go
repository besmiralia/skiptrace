package python

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// settings is the pytest config this package understands. Absent keys keep
// pytest's defaults. A present key replaces the default, even when the value
// is empty.
type settings struct {
	pythonFiles []string
	hasFiles    bool
	testPaths   []string
	hasPaths    bool
	noRecurse   []string
	hasRecurse  bool
	addopts     []string
	hasAddopts  bool
}

func (s settings) filePatterns() []string {
	if s.hasFiles {
		return s.pythonFiles
	}
	return defaultPythonFiles
}

func (s settings) dirSkips() []string {
	if s.hasRecurse {
		return s.noRecurse
	}
	return defaultNoRecurse
}

type loadedConfig struct {
	found bool
	dir   string
	s     settings
}

// roots are the directories pytest searches when the command line names none.
// testpaths are relative to the directory that holds the config file.
func (c loadedConfig) roots(cwd string) []string {
	if !c.s.hasPaths || len(c.s.testPaths) == 0 {
		return []string{filepath.Clean(cwd)}
	}
	base := c.dir
	if base == "" {
		base = cwd
	}
	out := make([]string, 0, len(c.s.testPaths))
	for _, p := range c.s.testPaths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		if filepath.IsAbs(p) {
			out = append(out, filepath.Clean(p))
			continue
		}
		out = append(out, filepath.Clean(filepath.Join(base, filepath.FromSlash(p))))
	}
	if len(out) == 0 {
		return []string{filepath.Clean(cwd)}
	}
	return out
}

// findConfig walks from cwd up through repoRoot. The closest directory with a
// pytest config wins. In that directory the file order is pytest.ini,
// .pytest.ini, pyproject.toml, tox.ini, then setup.cfg.
func findConfig(cwd, repoRoot string) (loadedConfig, error) {
	dir := filepath.Clean(cwd)
	root := filepath.Clean(repoRoot)
	if !inside(root, dir) {
		return loadedConfig{}, nil
	}
	for {
		cfg, err := configInDir(dir)
		if err != nil {
			return loadedConfig{}, err
		}
		if cfg.found {
			cfg.dir = dir
			return cfg, nil
		}
		if dir == root {
			return loadedConfig{}, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return loadedConfig{}, nil
		}
		dir = parent
	}
}

func configInDir(dir string) (loadedConfig, error) {
	if cfg, ok, err := iniCandidate(filepath.Join(dir, "pytest.ini"), "pytest", true); err != nil || ok {
		return cfg, err
	}
	if cfg, ok, err := iniCandidate(filepath.Join(dir, ".pytest.ini"), "pytest", true); err != nil || ok {
		return cfg, err
	}
	if cfg, ok, err := tomlCandidate(filepath.Join(dir, "pyproject.toml")); err != nil || ok {
		return cfg, err
	}
	if cfg, ok, err := iniCandidate(filepath.Join(dir, "tox.ini"), "pytest", false); err != nil || ok {
		return cfg, err
	}
	if cfg, ok, err := iniCandidate(filepath.Join(dir, "setup.cfg"), "tool:pytest", false); err != nil || ok {
		return cfg, err
	}
	return loadedConfig{}, nil
}

// iniCandidate reads one ini file. fileWins is set for pytest.ini: the file
// is the pytest config even when it has no [pytest] section. tox.ini and
// setup.cfg count only when they contain their pytest section.
func iniCandidate(path, section string, fileWins bool) (loadedConfig, bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return loadedConfig{}, false, nil
		}
		return loadedConfig{}, false, err
	}
	text := string(b)
	if !fileWins && !iniContains(text, section) {
		return loadedConfig{}, false, nil
	}
	m, err := parseINI(text, section)
	if err != nil {
		return loadedConfig{}, false, err
	}
	s, err := settingsFromINI(m)
	if err != nil {
		return loadedConfig{}, false, err
	}
	return loadedConfig{found: true, s: s}, true, nil
}

func tomlCandidate(path string) (loadedConfig, bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return loadedConfig{}, false, nil
		}
		return loadedConfig{}, false, err
	}
	body, found, err := tomlSection(string(b), "tool.pytest.ini_options")
	if err != nil || !found {
		return loadedConfig{}, false, err
	}
	m, err := parseTOMLTable(body)
	if err != nil {
		return loadedConfig{}, false, err
	}
	s, err := settingsFromMap(m)
	if err != nil {
		return loadedConfig{}, false, err
	}
	return loadedConfig{found: true, s: s}, true, nil
}

func settingsFromINI(m map[string]string) (settings, error) {
	var s settings
	if v, ok := m["python_files"]; ok {
		s.pythonFiles = strings.Fields(v)
		s.hasFiles = true
	}
	if v, ok := m["testpaths"]; ok {
		s.testPaths = strings.Fields(v)
		s.hasPaths = true
	}
	if v, ok := m["norecursedirs"]; ok {
		s.noRecurse = strings.Fields(v)
		s.hasRecurse = true
	}
	if v, ok := m["addopts"]; ok {
		args, err := splitAddopts(v)
		if err != nil {
			return settings{}, err
		}
		s.addopts = args
		s.hasAddopts = true
	}
	return s, nil
}

func settingsFromMap(m map[string]any) (settings, error) {
	var s settings
	if v, ok := m["python_files"]; ok {
		list, err := stringList(v)
		if err != nil {
			return settings{}, err
		}
		s.pythonFiles = list
		s.hasFiles = true
	}
	if v, ok := m["testpaths"]; ok {
		list, err := stringList(v)
		if err != nil {
			return settings{}, err
		}
		s.testPaths = list
		s.hasPaths = true
	}
	if v, ok := m["norecursedirs"]; ok {
		list, err := stringList(v)
		if err != nil {
			return settings{}, err
		}
		s.noRecurse = list
		s.hasRecurse = true
	}
	if v, ok := m["addopts"]; ok {
		args, err := parseAddoptsValue(v)
		if err != nil {
			return settings{}, err
		}
		s.addopts = args
		s.hasAddopts = true
	}
	return s, nil
}

func stringList(v any) ([]string, error) {
	switch t := v.(type) {
	case string:
		return strings.Fields(t), nil
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			s, ok := e.(string)
			if !ok {
				return nil, errLeave
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, errLeave
	}
}

func parseAddoptsValue(v any) ([]string, error) {
	switch t := v.(type) {
	case string:
		return splitAddopts(t)
	case []any:
		out := make([]string, 0, len(t))
		for _, e := range t {
			s, ok := e.(string)
			if !ok {
				return nil, errLeave
			}
			if hasShellMeta(s) {
				return nil, errLeave
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, errLeave
	}
}

func hasShellMeta(s string) bool {
	return strings.ContainsAny(s, "$`|&;<>")
}

// splitAddopts splits an ini addopts string on whitespace. Quotes group one
// argument. Shell metacharacters and unclosed quotes refuse the split: pytest
// would not see the same argv.
func splitAddopts(s string) ([]string, error) {
	if hasShellMeta(s) {
		return nil, errLeave
	}
	var out []string
	var b strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\n' {
				return nil, errLeave
			}
			if quote == '"' && c == '\\' {
				if i+1 >= len(s) {
					return nil, errLeave
				}
				i++
				b.WriteByte(s[i])
				continue
			}
			if c == quote {
				quote = 0
				continue
			}
			b.WriteByte(c)
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '\\' {
			return nil, errLeave
		}
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			if b.Len() > 0 {
				out = append(out, b.String())
				b.Reset()
			}
			continue
		}
		b.WriteByte(c)
	}
	if quote != 0 {
		return nil, errLeave
	}
	if b.Len() > 0 {
		out = append(out, b.String())
	}
	return out, nil
}

func iniContains(data, section string) bool {
	data = strings.TrimPrefix(data, "\uFEFF")
	for _, line := range strings.Split(data, "\n") {
		name, ok := iniHeader(strings.TrimSpace(strings.TrimRight(line, "\r")))
		if ok && name == section {
			return true
		}
	}
	return false
}

func iniHeader(trim string) (string, bool) {
	if !strings.HasPrefix(trim, "[") {
		return "", false
	}
	end := strings.IndexByte(trim, ']')
	if end < 0 {
		return "", false
	}
	rest := strings.TrimSpace(trim[end+1:])
	if rest != "" && !strings.HasPrefix(rest, "#") && !strings.HasPrefix(rest, ";") {
		return "", false
	}
	name := strings.TrimSpace(trim[1:end])
	if name == "" {
		return "", false
	}
	return name, true
}

func parseINI(data, section string) (map[string]string, error) {
	data = strings.TrimPrefix(data, "\uFEFF")
	vals := map[string]string{}
	in := false
	var key string
	var have bool
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimRight(line, "\r")
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") || strings.HasPrefix(trim, ";") {
			continue
		}
		if name, ok := iniHeader(trim); ok {
			in = name == section
			have = false
			key = ""
			continue
		}
		if !in {
			continue
		}
		if strings.Contains(trim, `"""`) || strings.Contains(trim, "'''") {
			return nil, errLeave
		}
		if (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) && have {
			if vals[key] == "" {
				vals[key] = trim
			} else {
				vals[key] += "\n" + trim
			}
			continue
		}
		k, v, ok := splitINILine(trim)
		if !ok {
			return nil, errLeave
		}
		key = strings.ToLower(k)
		vals[key] = v
		have = true
	}
	return vals, nil
}

func splitINILine(line string) (string, string, bool) {
	i := strings.IndexAny(line, "=:")
	if i <= 0 {
		return "", "", false
	}
	k := strings.TrimSpace(line[:i])
	v := strings.TrimSpace(line[i+1:])
	if k == "" || strings.ContainsAny(k, " \t[]") {
		return "", "", false
	}
	return k, v, true
}

func tomlSection(data, name string) (string, bool, error) {
	data = strings.TrimPrefix(data, "\uFEFF")
	var b strings.Builder
	in := false
	found := false
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimRight(line, "\r")
		trim := strings.TrimSpace(line)
		if in && strings.HasPrefix(trim, "[[") {
			return "", true, errLeave
		}
		if hdr, ok := tomlHeader(line); ok {
			if in {
				break
			}
			if hdr == name {
				in = true
				found = true
			}
			continue
		}
		if in {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	if !found {
		return "", false, nil
	}
	return b.String(), true, nil
}

func tomlHeader(line string) (string, bool) {
	s := strings.TrimSpace(line)
	if len(s) < 3 || s[0] != '[' || strings.HasPrefix(s, "[[") {
		return "", false
	}
	end := strings.IndexByte(s, ']')
	if end < 0 {
		return "", false
	}
	rest := strings.TrimSpace(s[end+1:])
	if rest != "" && !strings.HasPrefix(rest, "#") {
		return "", false
	}
	name := strings.TrimSpace(s[1:end])
	if name == "" || strings.ContainsAny(name, "[]\"'") {
		return "", false
	}
	return name, true
}

type scanner struct {
	s string
	i int
}

func (sc *scanner) eof() bool { return sc.i >= len(sc.s) }

func (sc *scanner) peek() byte {
	if sc.eof() {
		return 0
	}
	return sc.s[sc.i]
}

func (sc *scanner) consume(c byte) bool {
	if sc.i < len(sc.s) && sc.s[sc.i] == c {
		sc.i++
		return true
	}
	return false
}

func (sc *scanner) skipWS() {
	for !sc.eof() {
		switch sc.peek() {
		case ' ', '\t', '\n', '\r':
			sc.i++
		default:
			return
		}
	}
}

func (sc *scanner) skipWSComments() {
	for !sc.eof() {
		switch sc.peek() {
		case ' ', '\t', '\n', '\r':
			sc.i++
		case '#':
			for !sc.eof() && sc.peek() != '\n' {
				sc.i++
			}
		default:
			return
		}
	}
}

func (sc *scanner) triple() bool {
	if sc.i+2 >= len(sc.s) {
		return false
	}
	q := sc.s[sc.i]
	return (q == '"' || q == '\'') && sc.s[sc.i+1] == q && sc.s[sc.i+2] == q
}

func parseTOMLTable(body string) (map[string]any, error) {
	if strings.Contains(body, `"""`) || strings.Contains(body, "'''") {
		return nil, errLeave
	}
	sc := scanner{s: body}
	out := map[string]any{}
	for {
		key, ok, err := sc.parseKey()
		if err != nil || !ok {
			if err != nil {
				return nil, err
			}
			break
		}
		sc.skipWS()
		if !sc.consume('=') {
			return nil, errLeave
		}
		val, err := sc.parseValue()
		if err != nil {
			return nil, err
		}
		out[strings.ToLower(key)] = val
	}
	return out, nil
}

func (sc *scanner) parseKey() (string, bool, error) {
	sc.skipWSComments()
	if sc.eof() {
		return "", false, nil
	}
	if sc.peek() == '"' || sc.peek() == '\'' {
		if sc.triple() {
			return "", false, errLeave
		}
		s, err := sc.parseString()
		if err != nil {
			return "", false, err
		}
		if s == "" {
			return "", false, errLeave
		}
		return s, true, nil
	}
	start := sc.i
	for !sc.eof() && isKeyChar(sc.peek()) {
		sc.i++
	}
	if start == sc.i {
		return "", false, errLeave
	}
	return sc.s[start:sc.i], true, nil
}

func isKeyChar(c byte) bool {
	return c == '_' || c == '-' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func (sc *scanner) parseValue() (any, error) {
	sc.skipWS()
	if sc.eof() {
		return nil, errLeave
	}
	switch sc.peek() {
	case '"', '\'':
		if sc.triple() {
			return nil, errLeave
		}
		return sc.parseString()
	case '[':
		return sc.parseArray()
	case '{':
		return nil, errLeave
	}
	if sc.consumeIdent("true") {
		return true, nil
	}
	if sc.consumeIdent("false") {
		return false, nil
	}
	if err := sc.parseNumber(); err != nil {
		return nil, err
	}
	return 0, nil
}

func (sc *scanner) consumeIdent(w string) bool {
	if !strings.HasPrefix(sc.s[sc.i:], w) {
		return false
	}
	after := sc.i + len(w)
	if after < len(sc.s) && isKeyChar(sc.s[after]) {
		return false
	}
	sc.i = after
	return true
}

func (sc *scanner) parseString() (string, error) {
	q := sc.peek()
	sc.i++
	var b strings.Builder
	for !sc.eof() {
		c := sc.peek()
		if c == q {
			sc.i++
			return b.String(), nil
		}
		if c == '\n' {
			return "", errLeave
		}
		if q == '"' && c == '\\' {
			sc.i++
			if sc.eof() {
				return "", errLeave
			}
			esc := sc.peek()
			sc.i++
			switch esc {
			case '\\', '"':
				b.WriteByte(esc)
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			case 'r':
				b.WriteByte('\r')
			default:
				return "", errLeave
			}
			continue
		}
		b.WriteByte(c)
		sc.i++
	}
	return "", errLeave
}

func (sc *scanner) parseArray() ([]any, error) {
	if !sc.consume('[') {
		return nil, errLeave
	}
	var elems []any
	for {
		sc.skipWSComments()
		if sc.eof() {
			return nil, errLeave
		}
		if sc.consume(']') {
			return elems, nil
		}
		v, err := sc.parseValue()
		if err != nil {
			return nil, err
		}
		elems = append(elems, v)
		sc.skipWSComments()
		if sc.consume(',') {
			continue
		}
		sc.skipWSComments()
		if sc.consume(']') {
			return elems, nil
		}
		return nil, errLeave
	}
}

func (sc *scanner) parseNumber() error {
	start := sc.i
	sc.consume('-')
	if sc.eof() || !isDigit(sc.peek()) {
		return errLeave
	}
	sc.i++
	for !sc.eof() && (isDigit(sc.peek()) || sc.peek() == '_') {
		sc.i++
	}
	if !sc.eof() && sc.peek() == '.' {
		sc.i++
		if sc.eof() || !isDigit(sc.peek()) {
			return errLeave
		}
		for !sc.eof() && (isDigit(sc.peek()) || sc.peek() == '_') {
			sc.i++
		}
	}
	if !sc.eof() && (sc.peek() == 'e' || sc.peek() == 'E') {
		sc.i++
		if !sc.eof() && (sc.peek() == '+' || sc.peek() == '-') {
			sc.i++
		}
		if sc.eof() || !isDigit(sc.peek()) {
			return errLeave
		}
		for !sc.eof() && (isDigit(sc.peek()) || sc.peek() == '_') {
			sc.i++
		}
	}
	raw := strings.ReplaceAll(sc.s[start:sc.i], "_", "")
	if _, err := strconv.ParseFloat(raw, 64); err != nil {
		return errLeave
	}
	return nil
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }
