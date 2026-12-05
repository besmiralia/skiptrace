package javaselect

import (
	"fmt"
	"strings"
)

// MarshalText encodes a test as "class#method" so a map[TestID]Deps can be
// stored in JSON. encoding/json requires map keys to be strings.
func (id TestID) MarshalText() ([]byte, error) {
	if id.Class == "" || strings.Contains(id.Class, "#") || strings.Contains(id.Method, "#") {
		return nil, fmt.Errorf("select: test id %q #%q cannot be a JSON key", id.Class, id.Method)
	}
	return []byte(id.Class + "#" + id.Method), nil
}

// UnmarshalText accepts the class#method form written by MarshalText.
// An empty method is a class-wide id.
func (id *TestID) UnmarshalText(text []byte) error {
	class, method, ok := strings.Cut(string(text), "#")
	if !ok || class == "" || strings.Contains(class, "#") || strings.Contains(method, "#") {
		return fmt.Errorf("select: bad test id %q", text)
	}
	id.Class = class
	id.Method = method
	return nil
}
