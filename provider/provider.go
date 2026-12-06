package provider

import "github.com/abradb/cadabra/schema"

// Provider is the interface that database providers must implement.
type Provider interface {
	// Name returns the provider name ("postgres", "mysql", etc.)
	Name() string

	// Connect establishes a connection using the provider config.
	Connect(config map[string]string) error

	// Close closes the database connection.
	Close() error

	// Introspect reads the current database schema for the given schema names.
	Introspect(schemaNames []string) (*schema.Schema, error)

	// MapType converts a generic ColumnType to the provider-specific SQL type string.
	MapType(ct schema.ColumnType) (string, error)

	// ReverseMapType converts a provider-specific SQL type to a generic ColumnType.
	ReverseMapType(sqlType string) schema.ColumnType

	// GenerateSQL produces SQL statements for a list of operations.
	GenerateSQL(ops []schema.Operation) ([]string, error)

	// Execute runs SQL statements within a transaction.
	Execute(statements []string) error

	// MapDefault converts a generic default value to provider-specific SQL.
	MapDefault(defaultVal string, colType schema.ColumnType) string

	// Metadata returns the provider's capabilities and supported types.
	Metadata() DBMetadata
}

// SchemaNormalizer is implemented by providers that store several declarations the same
// way, e.g. MySQL stores uuid as CHAR(36). NormalizeSchema rewrites the declared schema
// into the form introspection reports, so equivalent declarations aren't planned as
// changes. It must not change the SQL generated for the schema.
type SchemaNormalizer interface {
	NormalizeSchema(s *schema.Schema)
}
