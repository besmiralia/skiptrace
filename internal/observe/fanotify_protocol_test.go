package observe

import "testing"

func TestParseHelperProtocolGluedSTEVENTIncomplete(t *testing.T) {
	// Child stderr has no trailing newline, so the first STEVENT is glued on.
	// A later well-formed line must not leave Complete true.
	raw := []byte("child err without newlineSTEVENT open foo.go\nSTEVENT open bar.go\n")
	_, events, complete, inc := parseHelperProtocol(raw, "/repo")
	if complete {
		t.Fatalf("glued STEVENT kept a complete trace events=%d inc=%v", len(events), inc)
	}
}

func TestParseHelperProtocolPartialSTEVENTIncomplete(t *testing.T) {
	raw := []byte("STEVENT open bar.go\nSTEVENTopen foo.go")
	_, events, complete, inc := parseHelperProtocol(raw, "/repo")
	if complete {
		t.Fatalf("partial STEVENT kept a complete trace events=%d inc=%v", len(events), inc)
	}
}
