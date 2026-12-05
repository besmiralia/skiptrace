package expand

import (
	"github.com/besmiralia/skiptrace/internal/golang"
	"github.com/besmiralia/skiptrace/internal/java"
	"github.com/besmiralia/skiptrace/internal/jest"
	"github.com/besmiralia/skiptrace/internal/node"
	"github.com/besmiralia/skiptrace/internal/python"
	"github.com/besmiralia/skiptrace/internal/vitest"
)

// BuiltinFactory is the composition root for test-command expansion.
//
// To support a language, implement strategy.Strategy in a new package and add
// one New() call here. Do not parse that language in this package. Go stays
// first so a go test command is never offered to another strategy. Vitest and
// Jest stay ahead of Node: an npm test script that runs vitest or jest is
// one process, and the Node strategy still owns node --test. The first
// Applies wins.
func BuiltinFactory() *Factory {
	return NewFactory(
		golang.New(),
		python.New(),
		java.New(),
		vitest.New(),
		jest.New(),
		node.New(),
	)
}
