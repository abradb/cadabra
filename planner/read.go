package planner

import (
	"fmt"
	"io"
	"strings"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// DeclaredSchemaNames returns the schemas plan reads for declared schema s: the ones
// its tables, enums, views and other objects are in, or public when it declares none.
func DeclaredSchemaNames(s *schema.Schema) []string {
	return collectSchemaNames(s)
}

// ReadDatabase reads the tables and enums of the schemas schemaNames of database db,
// and with views also their views and materialized views, for visualize. It uses the
// introspection plan uses, which only reads the catalog (on PostgreSQL in a read-only
// transaction with a lock timeout), and never reads functions, procedures or triggers.
// log, if set, receives the database connected to and the schemas read, as with
// --verbose.
func ReadDatabase(db schema.DatabaseConfig, schemaNames []string, views bool, log io.Writer) (*schema.Schema, error) {
	prov, err := provider.Get(db.Type)
	if err != nil {
		return nil, err
	}
	if log != nil {
		fmt.Fprintf(log, "Connecting to %s\n", ConnectionSummary(db))
	}
	if err := prov.Connect(db.Config); err != nil {
		return nil, NewConnectError(db, err)
	}
	defer prov.Close()

	if log != nil {
		fmt.Fprintf(log, "Reading schemas: %s\n", strings.Join(schemaNames, ", "))
	}
	if vs, ok := prov.(provider.ViewScope); ok {
		if views {
			vs.ReadViewsIn(nil) // every schema read
		} else {
			vs.ReadViewsIn([]string{})
		}
	}
	if rs, ok := prov.(provider.RoutineScope); ok {
		rs.ReadRoutinesIn([]string{}, []string{})
	}
	s, err := prov.Introspect(schemaNames)
	if err != nil {
		return nil, fmt.Errorf("introspecting database: %w", err)
	}
	if !views {
		s.Views = nil
	}
	return s, nil
}
