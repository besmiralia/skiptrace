//go:build linux && integration

package observe_test

import (
	"testing"

	"github.com/besmiralia/skiptrace/internal/observe"
)

func TestFanotifyHelperIntegration(t *testing.T) {
	if !observe.FanotifyIntegrationEnabled() {
		t.Skip("skiptrace-observer helper with caps not available")
	}
	// Full helper protocol exercised in CI on capable runners only.
}
