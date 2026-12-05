package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"time"
)

const (
	Schema      = 1
	ObserverSem = 1
	FlakyWindow = 20
)

// ToolVersion is stored on each record. The release build overrides it with
// -X github.com/besmiralia/skiptrace/internal/model.ToolVersion=<tag>.
// Source builds stay "dev".
var ToolVersion = "dev"

type KeyMaterial struct {
	Schema      int               `json:"schema"`
	Name        string            `json:"name"`
	Argv        []string          `json:"argv"`
	Cwd         string            `json:"cwd"`
	Env         map[string]string `json:"env"`
	ObserverSem int               `json:"observer_sem"`
	Platform    string            `json:"platform"`
}

type Record struct {
	Schema      int          `json:"schema"`
	ID          string       `json:"id"`
	CommandKey  string       `json:"command_key"`
	CommandName string       `json:"command_name"`
	Key         KeyMaterial  `json:"key"`
	Observer    ObserverInfo `json:"observer"`
	Result      Result       `json:"result"`
	Inputs      []Input      `json:"inputs"`
	// JavaTests is a JSON object of per-test dependencies for one Maven test
	// command, keyed by class#method. model does not import the selector.
	// Empty means this command has no per-test selection.
	JavaTests json.RawMessage   `json:"java_tests,omitempty"`
	Roots     map[string]string `json:"roots,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
	Tool      string            `json:"tool"`
}

type ObserverInfo struct {
	Kind      string `json:"kind"`
	Kernel    string `json:"kernel,omitempty"`
	Semantics int    `json:"semantics"`
	Complete  bool   `json:"complete"`
}

type Result struct {
	Status     string `json:"status"`
	ExitCode   int    `json:"exit_code"`
	DurationMS int64  `json:"duration_ms"`
	Flaky      bool   `json:"flaky"`
	LogDigest  string `json:"log_digest"`
}

type Input struct {
	Kind  string `json:"k"`
	Path  string `json:"p"`
	Value string `json:"v"`
	Mode  string `json:"m,omitempty"`
}

type Mismatch struct {
	Kind     string `json:"kind"`
	Path     string `json:"path"`
	Recorded string `json:"recorded"`
	Current  string `json:"current"`
}

type Command struct {
	Name string   `json:"name"`
	Argv []string `json:"argv"`
	Cwd  string   `json:"cwd"`
	Lang []string `json:"lang,omitempty"`
	// ForceRun is set on commands produced by test-command expansion when the
	// parent command matched always_run. It is not part of the tests file.
	ForceRun bool `json:"-"`
}

func CanonicalJSON(v any) ([]byte, error) {
	return json.Marshal(v)
}

func CommandKey(km KeyMaterial) (string, error) {
	b, err := CanonicalJSON(km)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

func RecordID(r *Record) (string, error) {
	// ID is sha256 of canonical record with id cleared (stored records only).
	tmp := *r
	tmp.ID = ""
	b, err := CanonicalJSON(&tmp)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

func InputSetDigest(inputs []Input) (string, error) {
	type pair struct {
		K, P, V string
	}
	pairs := make([]pair, len(inputs))
	for i, in := range inputs {
		pairs[i] = pair{in.Kind, in.Path, in.Value}
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].K != pairs[j].K {
			return pairs[i].K < pairs[j].K
		}
		return pairs[i].P < pairs[j].P
	})
	b, err := CanonicalJSON(pairs)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}

func SortInputs(inputs []Input) {
	sort.Slice(inputs, func(i, j int) bool {
		if inputs[i].Kind != inputs[j].Kind {
			return inputs[i].Kind < inputs[j].Kind
		}
		return inputs[i].Path < inputs[j].Path
	})
}
