package main

import (
	"flag"
	"strings"
	"testing"
)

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
