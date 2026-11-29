package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestWriteChildThenEventsSeparatesSTEVENT(t *testing.T) {
	var buf bytes.Buffer
	writeChildThenEvents(&buf, []byte("child err without newline"), []string{stEvent("open foo.go"), stEvent("open bar.go")})
	got := buf.String()
	if !strings.Contains(got, "newline\nSTEVENT open foo.go\n") {
		t.Fatalf("first STEVENT glued onto stderr: %q", got)
	}
}
