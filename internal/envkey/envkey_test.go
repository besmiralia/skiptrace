package envkey_test

import (
	"strings"
	"testing"

	"github.com/besmiralia/skiptrace/internal/config"
	"github.com/besmiralia/skiptrace/internal/envkey"
)

func TestEnvHMACDoesNotStorePlaintextSecret(t *testing.T) {
	t.Setenv("MY_SECRET", "super-secret-value")
	key := []byte("test-hmac-key-32-bytes-long!!!!!")
	m := envkey.BuildEnvMap(key, &config.EnvCfg{Redact: []string{"*SECRET*"}})
	v := m["MY_SECRET"]
	if v == "" {
		t.Fatal("MY_SECRET missing from env map")
	}
	if !strings.HasPrefix(v, "hmac:") {
		t.Fatalf("expected hmac prefix, got %q", v)
	}
	if strings.Contains(v, "super-secret") {
		t.Fatal("plaintext secret leaked in env map")
	}
}

func TestCIVolatileEnvExcluded(t *testing.T) {
	t.Setenv("RUNNER_TRACKING_ID", "job-1")
	t.Setenv("RUNNER_NAME", "GitHub Actions 1")
	t.Setenv("ACTIONS_RUNTIME_TOKEN", "tok")
	t.Setenv("GITHUB_REF_PROTECTED", "true")
	t.Setenv("GITHUB_ARTIFACTS", "/tmp/artifacts")
	t.Setenv("GITHUB_ARTIFACTS_LIST", "/tmp/artifacts-list")
	t.Setenv("KEEP_ME", "yes")
	m := envkey.BuildEnvMap([]byte("k"), &config.EnvCfg{})
	for _, name := range []string{
		"RUNNER_TRACKING_ID",
		"RUNNER_NAME",
		"ACTIONS_RUNTIME_TOKEN",
		"GITHUB_REF_PROTECTED",
		"GITHUB_ARTIFACTS",
		"GITHUB_ARTIFACTS_LIST",
	} {
		if _, ok := m[name]; ok {
			t.Fatalf("%s should be excluded from the command key", name)
		}
	}
	if m["KEEP_ME"] == "" {
		t.Fatal("KEEP_ME should be part of the command key")
	}
}
