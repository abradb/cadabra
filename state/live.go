package state

import (
	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// LiveState reads current state by introspecting a live database.
type LiveState struct {
	Provider provider.Provider
	Schemas  []string // schema names to introspect (e.g. ["public"])
}

func (l *LiveState) ReadState() (*schema.Schema, error) {
	return l.Provider.Introspect(l.Schemas)
}
