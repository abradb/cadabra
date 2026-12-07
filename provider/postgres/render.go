package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// renderTable is the temporary table expressions are rendered on.
const renderTable = "cadabra_render"

// Limits for the rendering transaction. PostgreSQL evaluates the constant parts of an
// expression (immutable functions with constant arguments) when it stores it, even on
// an empty table, so a declared expression can make the server work.
const (
	renderStatementTimeout = "5s"
	renderLockTimeout      = "2s"
)

// RenderExpressions asks PostgreSQL how it would store each expression: it adds them
// to an empty temporary copy of table t, reads them back the way introspection does,
// and rolls everything back.
//
// Declared expressions are raw SQL pasted into ALTER TABLE ... CHECK (...) and CREATE
// INDEX ... WHERE (...), and plan is expected not to change anything. So each one is
// checked first (see checkExpression), the transaction has statement and lock
// timeouts, and after each statement the temporary table must have changed only by the
// one constraint or index added. An expression failing any of this isn't rendered.
func (p *PostgresProvider) RenderExpressions(t *schema.Table, exprs []provider.Expression) ([]provider.Rendering, error) {
	ctx := context.Background()
	tx, err := p.conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	for _, setting := range []string{
		"SET LOCAL statement_timeout = '" + renderStatementTimeout + "'",
		"SET LOCAL lock_timeout = '" + renderLockTimeout + "'",
		// checkExpression reads string literals this way, so the server must too.
		"SET LOCAL standard_conforming_strings = on",
	} {
		if err := execOne(ctx, tx, setting); err != nil {
			return nil, err
		}
	}

	source := quoteIdent(t.SchemaName) + "." + quoteIdent(t.Name)
	if err := execOne(ctx, tx, fmt.Sprintf("CREATE TEMP TABLE %s (LIKE %s)", renderTable, source)); err != nil {
		return nil, fmt.Errorf("creating a temporary copy of %s: %w", source, err)
	}
	var oid uint32
	if err := tx.QueryRow(ctx, "SELECT 'pg_temp."+renderTable+"'::regclass::oid").Scan(&oid); err != nil {
		return nil, err
	}

	out := make([]provider.Rendering, len(exprs))
	for i, e := range exprs {
		if err := expressionCheck(e.Expr); err != nil {
			out[i].Err = fmt.Errorf("not sent to the database because %w", err)
			continue
		}
		// Each expression in its own savepoint, so a failed one is undone and doesn't
		// stop the rest.
		if err := execOne(ctx, tx, "SAVEPOINT cadabra_render_expr"); err != nil {
			return nil, err
		}
		rendered, err := renderOne(ctx, tx, oid, i, e)
		if err != nil {
			out[i].Err = err
			if err := execOne(ctx, tx, "ROLLBACK TO SAVEPOINT cadabra_render_expr"); err != nil {
				return nil, err
			}
			continue
		}
		out[i].Expr = rendered
	}
	return out, nil
}

func renderOne(ctx context.Context, tx pgx.Tx, oid uint32, i int, e provider.Expression) (string, error) {
	before, err := readTableShape(ctx, tx, oid)
	if err != nil {
		return "", err
	}
	want := before
	name := fmt.Sprintf("%s_%d", renderTable, i)
	var stmt string
	if e.Check {
		stmt = fmt.Sprintf("ALTER TABLE pg_temp.%s ADD CONSTRAINT %s CHECK (%s)", renderTable, quoteIdent(name), e.Expr)
		want.Constraints++
	} else {
		stmt = fmt.Sprintf("CREATE INDEX %s ON pg_temp.%s (%s) WHERE (%s)", quoteIdent(name), renderTable, quoteCols(e.Columns), e.Expr)
		want.Indexes++
	}
	if err := execOne(ctx, tx, stmt); err != nil {
		return "", err
	}
	after, err := readTableShape(ctx, tx, oid)
	if err != nil {
		return "", err
	}
	if after != want {
		return "", errors.New("adding it changed more of the temporary table than the one constraint or index")
	}

	var rendered string
	if e.Check {
		err = tx.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
			WHERE conrelid = $1 AND conname = $2`, oid, name).Scan(&rendered)
	} else {
		err = tx.QueryRow(ctx, `SELECT pg_get_expr(ix.indpred, ix.indrelid) FROM pg_index ix
			JOIN pg_class c ON c.oid = ix.indexrelid
			WHERE ix.indrelid = $1 AND c.relname = $2`, oid, name).Scan(&rendered)
	}
	return schema.NormalizeCheckExpr(rendered), err
}

// tableShape is what adding a check constraint or an index may change about the
// temporary table: only one of the counts, by one.
type tableShape struct {
	Columns     string // name:type:not null of every column
	Constraints int
	Indexes     int
	Inheritance int // parents and children
	Owner       uint32
	RowSecurity bool
	Options     string
	Triggers    int
	Policies    int
}

func readTableShape(ctx context.Context, tx pgx.Tx, oid uint32) (tableShape, error) {
	var s tableShape
	err := tx.QueryRow(ctx, `SELECT
		  COALESCE((SELECT string_agg(attname || ':' || format_type(atttypid, atttypmod) || ':' || attnotnull, ',' ORDER BY attnum)
		            FROM pg_attribute WHERE attrelid = c.oid AND attnum > 0 AND NOT attisdropped), ''),
		  (SELECT count(*) FROM pg_constraint WHERE conrelid = c.oid),
		  (SELECT count(*) FROM pg_index WHERE indrelid = c.oid),
		  (SELECT count(*) FROM pg_inherits WHERE inhrelid = c.oid OR inhparent = c.oid),
		  c.relowner::int8, c.relrowsecurity, COALESCE(array_to_string(c.reloptions, ','), ''),
		  (SELECT count(*) FROM pg_trigger WHERE tgrelid = c.oid),
		  (SELECT count(*) FROM pg_policy WHERE polrelid = c.oid)
		FROM pg_class c WHERE c.oid = $1`, oid).Scan(&s.Columns, &s.Constraints, &s.Indexes, &s.Inheritance,
		&s.Owner, &s.RowSecurity, &s.Options, &s.Triggers, &s.Policies)
	return s, err
}

// expressionCheck is checkExpression; tests replace it to exercise the checks behind it.
var expressionCheck = checkExpression

// checkExpression refuses an expression that could reach outside the parentheses it
// is pasted into: one whose parentheses don't balance, or that contains a statement
// separator or comment, outside string literals and quoted identifiers. Quoting this
// scanner can't follow (dollar quoting, and $ generally) is refused too.
func checkExpression(expr string) error {
	depth := 0
	for i := 0; i < len(expr); i++ {
		switch c := expr[i]; {
		case c == '\'' || c == '"':
			// E'...' (E starting a token) is the only literal with backslash escapes,
			// with standard_conforming_strings on.
			escapes := c == '\'' && i > 0 && (expr[i-1] == 'E' || expr[i-1] == 'e') && (i < 2 || !isIdentByte(expr[i-2]))
			end, ok := endOfQuoted(expr, i, c, escapes)
			if !ok {
				return errors.New("it has an unterminated quote")
			}
			i = end
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth < 0 {
				return errors.New("it closes a parenthesis it didn't open")
			}
		case c == ';':
			return errors.New("it contains ;")
		case c == '-' && i+1 < len(expr) && expr[i+1] == '-',
			c == '/' && i+1 < len(expr) && expr[i+1] == '*':
			return errors.New("it contains a comment")
		case c == '$':
			return errors.New("it contains $")
		}
	}
	if depth != 0 {
		return errors.New("its parentheses don't balance")
	}
	return nil
}

// endOfQuoted returns the index of the quote closing the literal or identifier that
// opens at start. A doubled quote is part of it, as is a backslash-escaped character
// when escapes is set.
func endOfQuoted(s string, start int, quote byte, escapes bool) (int, bool) {
	for i := start + 1; i < len(s); i++ {
		switch {
		case escapes && s[i] == '\\':
			i++
		case s[i] == quote && i+1 < len(s) && s[i+1] == quote:
			i++
		case s[i] == quote:
			return i, true
		}
	}
	return 0, false
}

// isIdentByte reports whether c can be part of an unquoted identifier.
func isIdentByte(c byte) bool {
	return c == '_' || c == '$' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
}

// execOne runs a single statement with the extended protocol, which, unlike a plain
// Exec without arguments, rejects a string holding more than one statement.
func execOne(ctx context.Context, tx pgx.Tx, sql string) error {
	return tx.Conn().PgConn().ExecParams(ctx, sql, nil, nil, nil, nil).Read().Err
}

// renderView is the name of the temporary views queries are rendered as.
const renderView = "cadabra_render_view"

// renderViewStatement returns the statement that renders query as temporary view name.
// Tests replace it to exercise the checks after it.
var renderViewStatement = func(name, query string) string {
	return fmt.Sprintf("CREATE TEMP VIEW %s AS %s", quoteIdent(name), query)
}

// RenderViews asks PostgreSQL how it would store each view query: it creates each as a
// temporary view, reads back its definition and columns the way introspection does,
// and rolls everything back. Creating a view checks its query but doesn't run it, and
// PostgreSQL rejects a view whose WITH has a data-modifying statement.
//
// Declared queries are raw SQL pasted into CREATE TEMP VIEW ... AS, and plan is expected
// not to change anything. So each one passes the same checks as an expression first
// (see checkExpression: no ;, comment or $, and balanced parentheses), runs alone with
// the extended protocol in a transaction with statement and lock timeouts, and must
// have added exactly one temporary relation, the view. A query failing any of this
// isn't rendered.
func (p *PostgresProvider) RenderViews(queries []string) ([]provider.ViewRendering, error) {
	ctx := context.Background()
	tx, err := p.conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	for _, setting := range []string{
		"SET LOCAL statement_timeout = '" + renderStatementTimeout + "'",
		"SET LOCAL lock_timeout = '" + renderLockTimeout + "'",
		// checkExpression reads string literals this way, so the server must too.
		"SET LOCAL standard_conforming_strings = on",
	} {
		if err := execOne(ctx, tx, setting); err != nil {
			return nil, err
		}
	}

	out := make([]provider.ViewRendering, len(queries))
	for i, q := range queries {
		if err := expressionCheck(q); err != nil {
			out[i].Err = fmt.Errorf("not sent to the database because %w", err)
			continue
		}
		if err := execOne(ctx, tx, "SAVEPOINT cadabra_render_view"); err != nil {
			return nil, err
		}
		rendered, err := renderOneView(ctx, tx, i, q)
		if err != nil {
			out[i].Err = err
			out[i].Missing = missingObject(err)
			if err := execOne(ctx, tx, "ROLLBACK TO SAVEPOINT cadabra_render_view"); err != nil {
				return nil, err
			}
			continue
		}
		out[i] = rendered
	}
	return out, nil
}

func renderOneView(ctx context.Context, tx pgx.Tx, i int, query string) (provider.ViewRendering, error) {
	const countTemp = "SELECT count(*) FROM pg_class WHERE relnamespace = pg_my_temp_schema()"
	var before, after int
	if err := tx.QueryRow(ctx, countTemp).Scan(&before); err != nil {
		return provider.ViewRendering{}, err
	}
	name := fmt.Sprintf("%s_%d", renderView, i)
	if err := execOne(ctx, tx, renderViewStatement(name, query)); err != nil {
		return provider.ViewRendering{}, err
	}
	if err := tx.QueryRow(ctx, countTemp).Scan(&after); err != nil {
		return provider.ViewRendering{}, err
	}
	var oid uint32
	var kind string
	err := tx.QueryRow(ctx, `SELECT oid, relkind::text FROM pg_class
		WHERE relnamespace = pg_my_temp_schema() AND relname = $1`, name).Scan(&oid, &kind)
	if err != nil {
		return provider.ViewRendering{}, err
	}
	if after != before+1 || kind != "v" {
		return provider.ViewRendering{}, errors.New("creating it changed more than the one temporary view")
	}

	var def string
	if err := tx.QueryRow(ctx, "SELECT pg_get_viewdef($1::oid, true)", oid).Scan(&def); err != nil {
		return provider.ViewRendering{}, err
	}
	rows, err := tx.Query(ctx, `SELECT attname, format_type(atttypid, atttypmod) FROM pg_attribute
		WHERE attrelid = $1 AND attnum > 0 AND NOT attisdropped ORDER BY attnum`, oid)
	if err != nil {
		return provider.ViewRendering{}, err
	}
	columns, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (schema.ViewColumn, error) {
		var c schema.ViewColumn
		err := row.Scan(&c.Name, &c.Type)
		return c, err
	})
	if err != nil {
		return provider.ViewRendering{}, err
	}
	return provider.ViewRendering{Definition: schema.CleanViewDefinition(schema.DialectStandard, def), Columns: columns}, nil
}

// missingObject reports whether err says a table, column, function, type or schema
// doesn't exist.
func missingObject(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	switch pgErr.Code {
	case "42P01", "42703", "42883", "42704", "3F000":
		return true
	}
	return false
}

// RewriteForInspect writes each view's query in a form that PostgreSQL stores as it is.
// pg_get_viewdef's rendering of a query isn't always stored unchanged when it is created
// again: an implicit cast it leaves out can come back explicit, e.g. IN ('a', 'b') on a
// varchar column. So the rendering is rendered again (see RenderViews), up to a few
// times, until it stays the same, and inspect writes that. A query that can't be
// rendered is written as read.
func (p *PostgresProvider) RewriteForInspect(s *schema.Schema) {
	for round := 0; round < 3; round++ {
		var views []*schema.View
		var queries []string
		for _, v := range s.Views {
			views = append(views, v)
			queries = append(queries, v.Definition)
		}
		if len(queries) == 0 {
			return
		}
		renderings, err := p.RenderViews(queries)
		if err != nil {
			return
		}
		changed := false
		for i, v := range views {
			r := renderings[i]
			if r.Err != nil || schema.ViewDefinitionsEqual(schema.DialectStandard, "", r.Definition, v.Definition) {
				continue
			}
			v.Definition = r.Definition
			changed = true
		}
		if !changed {
			return
		}
	}
}
