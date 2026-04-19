package state

import "github.com/abradb/cadabra/schema"

// Reader reads the current database state.
type Reader interface {
	ReadState() (*schema.Schema, error)
}

// Writer persists the current database state.
type Writer interface {
	WriteState(s *schema.Schema) error
}
