package main

import (
	"flag"
	"strings"
	"testing"
)

func TestVersionLineUsesReleaseStamp(t *testing.T) {
	prevVersion, prevCommit := version, commit
	t.Cleanup(func() {
		version, commit = prevVersion, prevCommit
	})

	version, commit = "dev", ""
	if got := versionLine(); got != "skiptrace dev" {
		t.Fatalf("source build: %q", got)
	}
	version, commit = "v1.0.0", "0123456789abcdef"
	if got := versionLine(); got != "skiptrace v1.0.0 (0123456789abcdef)" {
		t.Fatalf("release build: %q", got)
	}
}

func TestObserverFlagHelpOmitsFake(t *testing.T) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	var observer string
	fs.StringVar(&observer, "observer", "", observerFlagUsage)
	usage := fs.Lookup("observer").Usage
	if strings.Contains(strings.ToLower(usage), "fake") {
		t.Fatalf("production help advertises fake: %q", usage)
	}
	for _, want := range []string{"auto", "strace", "fanotify-helper"} {
		if !strings.Contains(usage, want) {
			t.Fatalf("help %q missing %s", usage, want)
		}
	}
}
