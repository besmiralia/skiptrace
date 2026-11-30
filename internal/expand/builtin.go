package expand

import (
	"github.com/besmiralia/skiptrace/internal/golang"
	"github.com/besmiralia/skiptrace/internal/java"
	"github.com/besmiralia/skiptrace/internal/node"
	"github.com/besmiralia/skiptrace/internal/python"
)

// BuiltinFactory is the composition root for test-command expansion.
//
// To support a language, implement strategy.Strategy in a new package and add
// one New() call here. Do not parse that language in this package. Go stays
// first so a go test command is never offered to another strategy. Order after
// that does not matter: the first Applies wins.
func BuiltinFactory() *Factory {
	return NewFactory(
		golang.New(),
		python.New(),
		java.New(),
		node.New(),
	)
}
