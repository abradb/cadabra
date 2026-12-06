package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// renderTable is the temporary table expressions are rendered on.
const renderTable = "cadabra_render"

// RenderExpressions asks PostgreSQL how it would store each expression: it adds them
// to an empty temporary copy of table t, reads them back the way introspection does,
// and rolls everything back. An empty table means no row is checked or indexed, and the
// copy only takes the lock that reading t's definition needs.
func (p *PostgresProvider) RenderExpressions(t *schema.Table, exprs []provider.Expression) ([]string, error) {
	ctx := context.Background()
	tx, err := p.conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	source := quoteIdent(t.SchemaName) + "." + quoteIdent(t.Name)
	if err := execOne(ctx, tx, fmt.Sprintf("CREATE TEMP TABLE %s (LIKE %s)", renderTable, source)); err != nil {
		return nil, fmt.Errorf("creating a temporary copy of %s: %w", source, err)
	}

	out := make([]string, len(exprs))
	for i, e := range exprs {
		// Each expression in its own savepoint, so an invalid one doesn't stop the rest.
		if err := execOne(ctx, tx, "SAVEPOINT cadabra_render_expr"); err != nil {
			return nil, err
		}
		rendered, err := renderOne(ctx, tx, i, e)
		if err != nil {
			if err := execOne(ctx, tx, "ROLLBACK TO SAVEPOINT cadabra_render_expr"); err != nil {
				return nil, err
			}
			continue
		}
		out[i] = rendered
	}
	return out, nil
}

func renderOne(ctx context.Context, tx pgx.Tx, i int, e provider.Expression) (string, error) {
	name := fmt.Sprintf("%s_%d", renderTable, i)
	var rendered string
	if e.Check {
		if err := execOne(ctx, tx, fmt.Sprintf("ALTER TABLE pg_temp.%s ADD CONSTRAINT %s CHECK (%s)",
			renderTable, quoteIdent(name), e.Expr)); err != nil {
			return "", err
		}
		err := tx.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
			WHERE conrelid = 'pg_temp.`+renderTable+`'::regclass AND conname = $1`, name).Scan(&rendered)
		return schema.NormalizeCheckExpr(rendered), err
	}
	if err := execOne(ctx, tx, fmt.Sprintf("CREATE INDEX %s ON pg_temp.%s (%s) WHERE (%s)",
		quoteIdent(name), renderTable, quoteCols(e.Columns), e.Expr)); err != nil {
		return "", err
	}
	err := tx.QueryRow(ctx, `SELECT pg_get_expr(ix.indpred, ix.indrelid) FROM pg_index ix
		JOIN pg_class c ON c.oid = ix.indexrelid
		WHERE ix.indrelid = 'pg_temp.`+renderTable+`'::regclass AND c.relname = $1`, name).Scan(&rendered)
	return schema.NormalizeCheckExpr(rendered), err
}

// execOne runs a single statement with the extended protocol, which, unlike a plain
// Exec without arguments, rejects a string holding more than one statement. Declared
// expressions are raw SQL, so this keeps one from running anything else.
func execOne(ctx context.Context, tx pgx.Tx, sql string) error {
	if strings.TrimSpace(sql) == "" {
		return nil
	}
	return tx.Conn().PgConn().ExecParams(ctx, sql, nil, nil, nil, nil).Read().Err
}
