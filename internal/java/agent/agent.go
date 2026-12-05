// Package agent builds a Java agent that opens a sentinel file at each JUnit
// test boundary. strace, which skiptrace already uses, sees those opens.
// The agent rewrites JUnit runner classes only, so it does not touch the
// classes under test.
package agent

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

//go:embed src/io/skiptrace/*.java
var sourceFS embed.FS

const manifest = "" +
	"Manifest-Version: 1.0\n" +
	"Premain-Class: io.skiptrace.Agent\n" +
	"Can-Redefine-Classes: false\n" +
	"Can-Retransform-Classes: true\n" +
	"\n"

// EnsureAgent writes the embedded agent sources into cacheDir, compiles them
// with javac, jars them, and returns the jar path. An existing jar is reused
// when the sources are unchanged.
func EnsureAgent(cacheDir string) (string, error) {
	if cacheDir == "" {
		return "", fmt.Errorf("cache dir is empty")
	}
	if _, err := exec.LookPath("javac"); err != nil {
		return "", fmt.Errorf("javac not found: %w", err)
	}
	if _, err := exec.LookPath("jar"); err != nil {
		return "", fmt.Errorf("jar not found: %w", err)
	}
	sum, err := sourceHash()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	jarPath, err := filepath.Abs(filepath.Join(cacheDir, "skiptrace-agent-"+sum+".jar"))
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(jarPath); err == nil && !st.IsDir() && st.Size() > 0 {
		return jarPath, nil
	}

	work, err := os.MkdirTemp(cacheDir, "build-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)

	var javaFiles []string
	err = fs.WalkDir(sourceFS, "src", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(work, path), 0o755)
		}
		body, err := sourceFS.ReadFile(path)
		if err != nil {
			return err
		}
		out := filepath.Join(work, path)
		if err := os.WriteFile(out, body, 0o644); err != nil {
			return err
		}
		if strings.HasSuffix(path, ".java") {
			javaFiles = append(javaFiles, out)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(javaFiles) == 0 {
		return "", fmt.Errorf("no Java sources embedded")
	}
	sort.Strings(javaFiles)

	classes := filepath.Join(work, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		return "", err
	}
	args := append([]string{"--release", "8", "-encoding", "UTF-8", "-d", classes}, javaFiles...)
	if out, err := exec.Command("javac", args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("javac: %w\n%s", err, out)
	}

	manifestPath := filepath.Join(work, "manifest.mf")
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o644); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(cacheDir, "agent-*.jar")
	if err != nil {
		return "", err
	}
	tmpName := tmp.Name()
	if err := tmp.Close(); err != nil {
		return "", err
	}
	defer os.Remove(tmpName)
	jarCmd := exec.Command("jar", "cfm", tmpName, manifestPath, "-C", classes, ".")
	if out, err := jarCmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("jar: %w\n%s", err, out)
	}
	if err := os.Rename(tmpName, jarPath); err != nil {
		if st, statErr := os.Stat(jarPath); statErr == nil && !st.IsDir() && st.Size() > 0 {
			return jarPath, nil
		}
		return "", err
	}
	return jarPath, nil
}

func sourceHash() (string, error) {
	entries, err := sourceFS.ReadDir("src/io/skiptrace")
	if err != nil {
		return "", err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".java") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	h := sha256.New()
	h.Write([]byte("javac --release 8\n"))
	h.Write([]byte(manifest))
	for _, name := range names {
		body, err := sourceFS.ReadFile("src/io/skiptrace/" + name)
		if err != nil {
			return "", err
		}
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(body)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ToolOptions is the JAVA_TOOL_OPTIONS value that installs the agent and
// passes probeDir as its argument. The HotSpot environment parser splits on
// unquoted whitespace and strips matching quotes, so a path that contains
// spaces is wrapped in quotes.
func ToolOptions(jarPath, probeDir string) string {
	opt := "-javaagent:" + jarPath + "=" + probeDir
	return quoteToolOption(opt)
}

func quoteToolOption(opt string) string {
	if !strings.ContainsAny(opt, " \t\n\r\v\f") {
		return opt
	}
	if !strings.Contains(opt, `"`) {
		return `"` + opt + `"`
	}
	if !strings.Contains(opt, "'") {
		return "'" + opt + "'"
	}
	var b strings.Builder
	for _, r := range opt {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f' {
			b.WriteByte('"')
			b.WriteRune(r)
			b.WriteByte('"')
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
