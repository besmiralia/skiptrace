// skiptrace-observer is the privileged fanotify helper (cap_sys_admin+ep only).
// It resolves paths via readlink on event fds and never reads file contents.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"log/syslog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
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

func auditLog(msg string) {
	log.Printf("skiptrace-observer: %s", msg)
	if w, err := syslog.New(syslog.LOG_AUTHPRIV|syslog.LOG_NOTICE, "skiptrace-observer"); err == nil {
		_ = w.Notice(msg)
	}
}

func probe(repo string) error {
	_, err := filepath.Abs(repo)
	return err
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
	auditLog("start uid=" + fmt.Sprint(os.Getuid()))
	events, exitCode := observeAndRun(parts, repo)
	for _, e := range events {
		fmt.Println(e)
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
	auditLog("fanotify listener start")
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	<-sig
	auditLog("fanotify listener stop")
	return 0
}

func observeAndRun(argv []string, repo string) ([]string, int) {
	// Implemented in main_linux.go when fanotify is available.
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