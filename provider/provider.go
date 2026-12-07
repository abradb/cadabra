package provider

import (
	"fmt"

	"github.com/abradb/cadabra/schema"
)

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

	// Execute runs SQL statements in order. A provider whose DDL is transactional (see
	// TransactionalDDL) runs them in one transaction, so a failure leaves the database
	// unchanged; any other runs them one at a time. progress, if not nil, is called with
	// each statement's index just before it runs. A statement that fails is reported as
	// an *ExecError.
	Execute(statements []string, progress func(i int)) error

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

// Expression is a check constraint expression or partial index predicate declared on a
// table, for ExprRenderer.
type Expression struct {
	Check   bool     // a check constraint; otherwise an index predicate
	Expr    string   // as declared
	Columns []string // the index's columns, for a predicate
}

// ExprRenderer is implemented by providers that can ask the database how it would
// store declared expressions, e.g. PostgreSQL rewrites x BETWEEN 1 AND 2 as
// x >= 1 AND x <= 2. The planner uses it when a declared expression differs from the
// stored one only in text, to tell a change from a different spelling of the same
// expression. It must not change the database.
type ExprRenderer interface {
	// RenderExpressions returns the database's rendering of each expression on table t,
	// in the form introspection reports. An expression that can't be rendered safely
	// gets an error instead.
	RenderExpressions(t *schema.Table, exprs []Expression) ([]Rendering, error)
}

// ViewReader is implemented by providers that can list the views that use a table or
// column, with catalog queries only. The planner uses it for tables and columns a plan
// drops or changes in a way a view that uses them may not allow.
type ViewReader interface {
	// ColumnViews returns the views and materialized views that use a column of a
	// table, by name, qualified with their schema (on MySQL, database) when it isn't
	// the table's.
	ColumnViews(schemaName, table, column string) ([]string, error)

	// TableViews returns the views and materialized views that use any column of a
	// table, named as ColumnViews names them.
	TableViews(schemaName, table string) ([]string, error)

	// ViewsBlockColumnChanges reports whether the database refuses to drop a table or
	// column a view uses, or to change a column's type, as PostgreSQL does. MySQL
	// allows all three, and a view that uses a dropped table or column fails when it is
	// next read.
	ViewsBlockColumnChanges() bool
}

// ViewScope is implemented by providers that can read the views of only some schemas.
// plan reads only the views of schemas where the files declare views, as it manages no
// others, so that it doesn't wait for locks to read their definitions.
type ViewScope interface {
	// ReadViewsIn limits the views Introspect reads to those of schemas; nil reads the
	// views of every schema Introspect reads.
	ReadViewsIn(schemas []string)
}

// RoutineScope is implemented by providers that can read the functions, procedures and
// triggers of only some schemas. plan reads them only in the schemas where the files
// declare them, as it manages no others.
type RoutineScope interface {
	// ReadRoutinesIn limits the functions and procedures Introspect reads to those of
	// the schemas routines, and the triggers to those of the schemas triggers. nil, the
	// default, reads them in every schema Introspect reads.
	ReadRoutinesIn(routines, triggers []string)
}

// FunctionReader is implemented by providers that record what uses a function
// (PostgreSQL). The planner uses it to refuse a plan that drops a function other
// objects still use, which cadabra never drops with CASCADE. It runs catalog queries
// only.
type FunctionReader interface {
	// FunctionDependents returns the objects that use current function f, apart from
	// the function itself.
	FunctionDependents(f *schema.Function) ([]Dependent, error)
}

// TriggerReader is implemented by providers whose views can have triggers (PostgreSQL).
// The planner uses it to refuse a plan that drops and creates again a view with
// triggers the files don't declare, which dropping the view would drop. It runs catalog
// queries only.
type TriggerReader interface {
	// RelationTriggers returns the names of the triggers on a table or view.
	RelationTriggers(schemaName, name string) ([]string, error)
}

// ExtensionReader is implemented by providers with extensions (PostgreSQL). The planner
// uses it to refuse a plan that drops an extension other objects still use, which
// cadabra never drops with CASCADE. It runs catalog queries only.
type ExtensionReader interface {
	ExtensionDependents(name string) ([]Dependent, error)
}

// Dependent is an object that uses something an extension installed, or a function.
type Dependent struct {
	Description string // as the database describes it, e.g. column email of table users
	SchemaName  string // the table, view or index's table it belongs to, if any
	Relation    string
	Column      string // the column, if it is one or its default
	Extension   string // set when the object is another extension
	Trigger     string // set when the object is a trigger, of Relation
	View        bool   // set when the object is a view, Relation
	Function    string // set when the object is a function, by schema.FunctionKey
}

// ViewRenderer is implemented by providers that can ask the database how it would
// store a declared view's query, e.g. PostgreSQL adds casts and names every column. The
// planner uses it when a declared query differs from the stored one in text, to tell a
// change from a different spelling of the same query, and to learn the columns a
// changed query gives. It must not change the database.
type ViewRenderer interface {
	// RenderViews returns the database's rendering of each query, in the form
	// introspection reports. A query that can't be rendered safely gets an error
	// instead.
	RenderViews(queries []string) ([]ViewRendering, error)
}

// ViewRendering is the database's rendering of one view query.
type ViewRendering struct {
	Definition string              // as introspection reports it; "" when Err is set
	Columns    []schema.ViewColumn // the columns the query gives
	Err        error               // why the query could not be rendered

	// Missing is set with Err when the query uses a table, column, view or function that
	// doesn't exist, as when it uses one the same plan adds.
	Missing bool
}

// Rendering is the database's rendering of one Expression.
type Rendering struct {
	Expr string // as the database would store it; "" when Err is set
	Err  error  // why the expression could not be rendered
}

// ExecError is returned by Provider.Execute when a statement fails.
type ExecError struct {
	Index     int    // position of the failed statement in the statements passed to Execute; -1 if unknown
	Statement string // the statement that failed
	Err       error

	// Committed is how many of the statements, from the start, were committed before
	// the failure and stay applied: all before Index for a provider without
	// transactional DDL, and for one with it, any committed in an earlier transaction.
	Committed int

	// MaybeApplied is set when the connection was lost while the failed statement ran,
	// so the server may have run it without the client hearing back.
	MaybeApplied bool
}

func (e *ExecError) Error() string {
	if e.Statement == "" {
		return e.Err.Error()
	}
	return fmt.Sprintf("failed to execute %q: %v", e.Statement, e.Err)
}

func (e *ExecError) Unwrap() error {
	return e.Err
}

// TransactionalDDL reports whether p runs schema changes in a transaction that a failure
// rolls back. MySQL commits each DDL statement as it runs, so it can't.
func TransactionalDDL(p Provider) bool {
	return p.Metadata().Capabilities["transactional_ddl"]
}

// InspectRewriter is implemented by providers that write some introspected objects in
// another form for inspect, e.g. MySQL's ENUM column types as enum blocks. Planning the
// rewritten schema against the same database must show no changes.
type InspectRewriter interface {
	RewriteForInspect(s *schema.Schema)
}
