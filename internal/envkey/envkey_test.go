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
