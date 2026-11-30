// skiptrace-observer is the privileged fanotify helper (cap_sys_admin+ep only).
// It resolves paths via readlink on event fds and never reads file contents.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"log/syslog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

// version and commit are stamped by the release build (-X main.version, -X main.commit).
var (
	version = "dev"
	commit  = ""
)

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "--probe" {
		repo := "."
		if len(os.Args) >= 3 {
			repo = os.Args[2]
		}
		if err := probe(repo); err != nil {
			fmt.Fprintf(os.Stderr, "probe failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("ok")
		os.Exit(0)
	}
	if len(os.Args) >= 2 && os.Args[1] == "--run" {
		runSubcommand()
		return
	}
	os.Exit(runFanotifyLoop())
}

func stEvent(payload string) string { return "STEVENT " + payload }

// writeChildThenEvents writes child stderr, then protocol lines. A missing
// trailing newline would glue the first STEVENT onto the child's last line.
func writeChildThenEvents(w io.Writer, childErr []byte, eventLines []string) {
	if len(childErr) > 0 {
		_, _ = w.Write(childErr)
		if childErr[len(childErr)-1] != '\n' {
			_, _ = w.Write([]byte("\n"))
		}
	}
	for _, e := range eventLines {
		fmt.Fprintln(w, e)
	}
}

func auditLog(msg string) {
	log.Printf("skiptrace-observer: %s", msg)
	if w, err := syslog.New(syslog.LOG_AUTHPRIV|syslog.LOG_NOTICE, "skiptrace-observer"); err == nil {
		_ = w.Notice(msg)
	}
}

func probe(repo string) error {
	if _, err := filepath.Abs(repo); err != nil {
		return err
	}
	return probeFanotify(repo)
}

// runSubcommand: simplified v1 runner that execs the child and emits open events
// from fanotify when built with linux tag; otherwise incomplete.
func runSubcommand() {
	repo := flagString("--repo", ".")
	scanner := bufio.NewScanner(os.Stdin)
	if !scanner.Scan() {
		os.Exit(2)
	}
	line := scanner.Text()
	parts := strings.Split(line, "\x00")
	if len(parts) == 0 {
		os.Exit(2)
	}
	auditLog(fmt.Sprintf("start uid=%d version=%s commit=%s", os.Getuid(), version, commit))
	_, childErr, eventLines, exitCode := observeAndRun(parts, repo)
	if len(childErr) > 0 && childErr[len(childErr)-1] != '\n' {
		_, _ = os.Stderr.Write([]byte("\n"))
	}
	for _, e := range eventLines {
		fmt.Fprintln(os.Stderr, e)
	}
	auditLog("stop")
	os.Exit(exitCode)
}

func flagString(name, def string) string {
	for i, a := range os.Args {
		if a == name && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
	}
	return def
}

func runFanotifyLoop() int {
	auditLog(fmt.Sprintf("fanotify listener start version=%s commit=%s", version, commit))
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	auditLog("fanotify listener stop")
	return 0
}

func observeAndRun(argv []string, repo string) (childStdout, childStderr []byte, eventLines []string, exitCode int) {
	return observeAndRunPlatform(argv, repo)
}

// HelperEvent JSON line protocol (subset of draft spec).
type HelperEvent struct {
	K    string `json:"k"`
	Path string `json:"p,omitempty"`
	Err  string `json:"e,omitempty"`
}

func emitJSON(e HelperEvent) {
	b, _ := json.Marshal(e)
	fmt.Println(string(b))
}
