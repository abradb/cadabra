package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// introspectLockTimeout limits how long introspection waits for a lock. Reading a
// view's definition (pg_get_viewdef) takes an ACCESS SHARE lock on the tables and views
// it uses, which waits behind a session holding an ACCESS EXCLUSIVE lock on one, such
// as a running ALTER TABLE.
const introspectLockTimeout = "5s"

// ReadViewsIn limits the views Introspect reads to those of the given schemas; nil, the
// default, reads the views of every schema it reads. plan reads only the schemas where
// the files declare views, so that it neither needs nor waits for the definitions of
// views it doesn't manage.
func (p *PostgresProvider) ReadViewsIn(schemas []string) {
	if schemas == nil {
		p.viewSchemas = nil
		return
	}
	p.viewSchemas = map[string]bool{}
	for _, s := range schemas {
		p.viewSchemas[s] = true
	}
}

// Introspect reads the current database schema, in a read-only transaction with a lock
// timeout (see introspectLockTimeout).
func (p *PostgresProvider) Introspect(schemaNames []string) (*schema.Schema, error) {
	ctx := context.Background()
	tx, err := p.conn.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if err := execOne(ctx, tx, "SET LOCAL lock_timeout = '"+introspectLockTimeout+"'"); err != nil {
		return nil, err
	}
	result, err := p.introspect(ctx, schemaNames)
	var locked *viewLockError
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &locked):
		tx.Rollback(ctx)
		return nil, p.explainViewLock(ctx, locked)
	case errors.As(err, &pgErr) && pgErr.Code == "55P03":
		return nil, fmt.Errorf("%w. Reading the schema waited more than %s for a lock that another session holds, as a "+
			"running ALTER TABLE does. Try again once the other session's transaction ends", err, introspectLockTimeout)
	}
	return result, err
}

func (p *PostgresProvider) introspect(ctx context.Context, schemaNames []string) (*schema.Schema, error) {
	result := &schema.Schema{
		Database: schema.DatabaseConfig{Type: "postgres"},
	}

	// Which of the schemas exist, so plan can create the missing ones.
	rows, err := p.conn.Query(ctx,
		`SELECT nspname FROM pg_namespace WHERE nspname = ANY($1) ORDER BY nspname`, schemaNames)
	if err != nil {
		return nil, fmt.Errorf("listing schemas: %w", err)
	}
	result.Schemas, err = pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("listing schemas: %w", err)
	}

	// Enums first, so columns in any schema can refer to enums in any other.
	enumNames := make(map[string]bool)
	for _, schemaName := range schemaNames {
		enums, err := p.introspectEnums(ctx, schemaName)
		if err != nil {
			return nil, fmt.Errorf("introspect enums in %q: %w", schemaName, err)
		}
		result.Enums = append(result.Enums, enums...)
		for _, e := range enums {
			enumNames[e.SchemaName+"."+e.Name] = true
		}
	}

	for _, schemaName := range schemaNames {
		tables, err := p.introspectTables(ctx, schemaName, enumNames, &result.Warnings)
		if err != nil {
			return nil, fmt.Errorf("introspect tables in %q: %w", schemaName, err)
		}
		result.Tables = append(result.Tables, tables...)
	}

	// Extensions are installed per database, so all are read, whatever the schemas.
	result.Extensions, err = p.introspectExtensions(ctx)
	if err != nil {
		return nil, fmt.Errorf("introspect extensions: %w", err)
	}

	for _, schemaName := range schemaNames {
		seqs, err := p.introspectSequences(ctx, schemaName, &result.Warnings)
		if err != nil {
			return nil, fmt.Errorf("introspect sequences in %q: %w", schemaName, err)
		}
		result.Sequences = append(result.Sequences, seqs...)
	}

	if err := p.conn.QueryRow(ctx, "SELECT current_user").Scan(&result.User); err != nil {
		return nil, fmt.Errorf("reading the current user: %w", err)
	}
	for _, schemaName := range schemaNames {
		if p.routineSchemas != nil && !p.routineSchemas[schemaName] {
			continue
		}
		if err := p.introspectFunctions(ctx, schemaName, result); err != nil {
			return nil, fmt.Errorf("introspect functions in %q: %w", schemaName, err)
		}
	}

	for _, schemaName := range schemaNames {
		if p.viewSchemas != nil && !p.viewSchemas[schemaName] {
			continue
		}
		views, err := p.introspectViews(ctx, schemaName, &result.Warnings)
		if err != nil {
			return nil, fmt.Errorf("introspect views in %q: %w", schemaName, err)
		}
		result.Views = append(result.Views, views...)
	}

	// Triggers last, as they belong to the tables and views.
	for _, schemaName := range schemaNames {
		if p.triggerSchemas != nil && !p.triggerSchemas[schemaName] {
			continue
		}
		if err := p.introspectTriggers(ctx, schemaName, result); err != nil {
			return nil, fmt.Errorf("introspect triggers in %q: %w", schemaName, err)
		}
	}

	return result, nil
}

// introspectExtensions reads the database's extensions, with the extensions each
// requires. plpgsql, which every database has, is left out.
func (p *PostgresProvider) introspectExtensions(ctx context.Context) ([]*schema.Extension, error) {
	rows, err := p.conn.Query(ctx,
		`SELECT e.extname, n.nspname, e.extversion,
		        ARRAY(SELECT r.extname FROM pg_depend d JOIN pg_extension r ON r.oid = d.refobjid
		              WHERE d.classid = 'pg_extension'::regclass AND d.objid = e.oid
		                AND d.refclassid = 'pg_extension'::regclass ORDER BY r.extname)
		 FROM pg_extension e
		 JOIN pg_namespace n ON n.oid = e.extnamespace
		 WHERE e.extname <> 'plpgsql'
		 ORDER BY e.extname`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*schema.Extension
	for rows.Next() {
		e := &schema.Extension{}
		if err := rows.Scan(&e.Name, &e.SchemaName, &e.Version, &e.Requires); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ExtensionDependents returns the objects that use what extension name installed (its
// types, functions, operators), apart from objects of an extension, or parts of one
// (such as a domain's constraint), which go with their extension: columns,
// defaults, indexes, constraints, triggers, views and other extensions. PostgreSQL
// refuses to drop the extension while they exist, without CASCADE. It runs catalog
// queries only.
func (p *PostgresProvider) ExtensionDependents(name string) ([]provider.Dependent, error) {
	rows, err := p.conn.Query(context.Background(),
		`WITH members AS (
		   SELECT m.classid, m.objid FROM pg_depend m JOIN pg_extension e ON e.oid = m.refobjid
		   WHERE m.refclassid = 'pg_extension'::regclass AND m.deptype = 'e' AND e.extname = $1
		   UNION ALL
		   SELECT 'pg_extension'::regclass, e.oid FROM pg_extension e WHERE e.extname = $1
		 )
		 SELECT DISTINCT pg_describe_object(d.classid, d.objid, d.objsubid),
		        COALESCE(rn.nspname, ''), COALESCE(r.relname, ''), COALESCE(a.attname, ''), COALESCE(x.extname, '')
		 FROM members m
		 JOIN pg_depend d ON d.refclassid = m.classid AND d.refobjid = m.objid AND d.deptype = 'n'
		 LEFT JOIN LATERAL (SELECT
		     CASE d.classid
		       WHEN 'pg_class'::regclass THEN COALESCE((SELECT i.indrelid FROM pg_index i WHERE i.indexrelid = d.objid), d.objid)
		       WHEN 'pg_rewrite'::regclass THEN (SELECT w.ev_class FROM pg_rewrite w WHERE w.oid = d.objid)
		       WHEN 'pg_attrdef'::regclass THEN (SELECT ad.adrelid FROM pg_attrdef ad WHERE ad.oid = d.objid)
		       WHEN 'pg_constraint'::regclass THEN (SELECT c.conrelid FROM pg_constraint c WHERE c.oid = d.objid)
		       WHEN 'pg_trigger'::regclass THEN (SELECT tg.tgrelid FROM pg_trigger tg WHERE tg.oid = d.objid)
		     END AS relid,
		     CASE d.classid
		       WHEN 'pg_class'::regclass THEN d.objsubid
		       WHEN 'pg_attrdef'::regclass THEN (SELECT ad.adnum FROM pg_attrdef ad WHERE ad.oid = d.objid)
		     END AS attnum) o ON true
		 LEFT JOIN pg_class r ON r.oid = o.relid
		 LEFT JOIN pg_namespace rn ON rn.oid = r.relnamespace
		 LEFT JOIN pg_attribute a ON a.attrelid = o.relid AND a.attnum = o.attnum AND o.attnum > 0
		 LEFT JOIN pg_extension x ON d.classid = 'pg_extension'::regclass AND x.oid = d.objid
		 WHERE NOT EXISTS (SELECT 1 FROM members m2 WHERE m2.classid = d.classid AND m2.objid = d.objid)
		   AND NOT EXISTS (SELECT 1 FROM pg_depend me WHERE me.classid = d.classid AND me.objid = d.objid
		                   AND me.deptype = 'e')
		   AND NOT EXISTS (SELECT 1 FROM pg_depend x
		                   JOIN pg_depend xe ON xe.classid = x.refclassid AND xe.objid = x.refobjid AND xe.deptype = 'e'
		                   WHERE x.classid = d.classid AND x.objid = d.objid AND x.deptype IN ('a', 'i'))
		 ORDER BY 1`, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []provider.Dependent
	for rows.Next() {
		var d provider.Dependent
		if err := rows.Scan(&d.Description, &d.SchemaName, &d.Relation, &d.Column, &d.Extension); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// introspectSequences reads the sequences of a schema. Sequences that are part of a
// column are left out, as declaring the column creates them: those of identity columns,
// and those of serial columns, which a column owns and is the only one to read its
// default from. A sequence that the column owning it shares with other columns'
// defaults is read, so that inspect output creates it for all of them. So are
// sequences that belong to an extension.
func (p *PostgresProvider) introspectSequences(ctx context.Context, schemaName string, warnings *[]string) ([]*schema.Sequence, error) {
	rows, err := p.conn.Query(ctx,
		`SELECT c.relname, format_type(s.seqtypid, NULL), s.seqstart, s.seqincrement, s.seqmin, s.seqmax,
		        s.seqcache, s.seqcycle, COALESCE(o.relname, ''), COALESCE(o.attname, ''), COALESCE(o.is_table, true)
		 FROM pg_sequence s
		 JOIN pg_class c ON c.oid = s.seqrelid
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 LEFT JOIN LATERAL (
		   SELECT t.relname, a.attname, d.refobjid, d.refobjsubid, t.relkind IN ('r', 'p') AS is_table
		   FROM pg_depend d
		   JOIN pg_class t ON t.oid = d.refobjid
		   JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = d.refobjsubid
		   WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid AND d.refclassid = 'pg_class'::regclass
		     AND d.deptype = 'a') o ON true
		 WHERE n.nspname = $1
		   AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass AND d.objid = c.oid
		                   AND d.deptype IN ('i', 'e'))
		   AND NOT (EXISTS (SELECT 1 FROM pg_attrdef ad
		                    JOIN pg_depend dd ON dd.classid = 'pg_attrdef'::regclass AND dd.objid = ad.oid
		                     AND dd.refclassid = 'pg_class'::regclass AND dd.refobjid = c.oid
		                    WHERE ad.adrelid = o.refobjid AND ad.adnum = o.refobjsubid)
		            AND (SELECT count(*) FROM pg_depend du WHERE du.classid = 'pg_attrdef'::regclass
		                 AND du.refclassid = 'pg_class'::regclass AND du.refobjid = c.oid) = 1)
		 ORDER BY c.relname`, schemaName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*schema.Sequence
	for rows.Next() {
		var (
			name, typ, table, column                    string
			start, increment, minValue, maxValue, cache int64
			cycle, ownerIsTable                         bool
		)
		if err := rows.Scan(&name, &typ, &start, &increment, &minValue, &maxValue, &cache, &cycle, &table, &column,
			&ownerIsTable); err != nil {
			return nil, err
		}
		seq := &schema.Sequence{Name: name, SchemaName: schemaName, Type: typ, Start: &start, Increment: &increment,
			MinValue: &minValue, MaxValue: &maxValue, Cache: &cache, Cycle: cycle}
		if table != "" && !ownerIsTable {
			*warnings = append(*warnings, fmt.Sprintf("sequence %q belongs to column %q of %q, which isn't a table cadabra "+
				"reads, so it is written without an owner", seq.Label(), column, table))
			table = ""
		}
		if table != "" {
			seq.OwnedBy = table + "." + column
			if _, _, ok := schema.SplitOwnedBy(seq.OwnedBy); !ok || strings.Contains(table, ".") {
				*warnings = append(*warnings, fmt.Sprintf("sequence %q belongs to column %q of table %q, which owned_by can't "+
					"name because of the dots in the names, so it is written without an owner", seq.Label(), column, table))
				seq.OwnedBy = ""
			}
		}
		out = append(out, schema.MinimalSequence(seq))
	}
	return out, rows.Err()
}

// introspectViews reads the views of a schema: their queries as pg_get_viewdef renders
// them, their columns, and the tables and views each uses. Views that belong to an
// extension are left out, as the extension manages them.
func (p *PostgresProvider) introspectViews(ctx context.Context, schemaName string, warnings *[]string) ([]*schema.View, error) {
	rows, err := p.conn.Query(ctx,
		`SELECT c.oid, c.relname, c.relkind = 'm',
		        COALESCE(array_to_string(c.reloptions, ', '), ''), c.relispopulated
		 FROM pg_class c
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE n.nspname = $1 AND c.relkind IN ('v', 'm')
		   AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_class'::regclass
		                   AND d.objid = c.oid AND d.deptype = 'e')
		 ORDER BY c.relname`, schemaName)
	if err != nil {
		return nil, err
	}
	type found struct {
		oid  uint32
		view *schema.View
	}
	var views []found
	for rows.Next() {
		var (
			oid          uint32
			name         string
			materialized bool
			options      string
			populated    bool
		)
		if err := rows.Scan(&oid, &name, &materialized, &options, &populated); err != nil {
			rows.Close()
			return nil, err
		}
		v := &schema.View{Name: name, SchemaName: schemaName, Materialized: materialized}
		// Written by inspect, so that applying its output creates the view as empty, but
		// not compared: refreshing the view fills it.
		v.WithNoData = materialized && !populated
		if options != "" {
			*warnings = append(*warnings, fmt.Sprintf("%s %q has options (%s) that cadabra can't declare, so they are "+
				"left out. A plan that replaces or rebuilds the view drops them", v.Kind(), v.Label(), options))
		}
		views = append(views, found{oid, v})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var out []*schema.View
	for _, f := range views {
		// One view at a time, so a lock timeout names the view.
		var def string
		if err := p.conn.QueryRow(ctx, "SELECT pg_get_viewdef($1::oid, true)", f.oid).Scan(&def); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "55P03" {
				return nil, &viewLockError{view: f.view, oid: f.oid, err: err}
			}
			return nil, fmt.Errorf("definition of %s: %w", f.view.Label(), err)
		}
		f.view.Definition = schema.CleanViewDefinition(schema.DialectStandard, def)
		if err := p.introspectViewColumns(ctx, f.oid, f.view); err != nil {
			return nil, fmt.Errorf("columns of %s: %w", f.view.Label(), err)
		}
		if err := p.introspectViewUses(ctx, f.oid, f.view); err != nil {
			return nil, fmt.Errorf("dependencies of %s: %w", f.view.Label(), err)
		}
		if err := p.introspectViewFunctions(ctx, f.oid, f.view); err != nil {
			return nil, fmt.Errorf("functions of %s: %w", f.view.Label(), err)
		}
		if f.view.Materialized {
			// A materialized view's indexes, read as a table's are.
			owner := &schema.Table{Name: f.view.Name, SchemaName: schemaName}
			if err := p.introspectIndexes(ctx, owner, nil, warnings); err != nil {
				return nil, fmt.Errorf("indexes of %s: %w", f.view.Label(), err)
			}
			f.view.Indexes, f.view.SkippedIndexes = owner.Indexes, owner.SkippedIndexes
		}
		out = append(out, f.view)
	}
	return out, nil
}

func (p *PostgresProvider) introspectViewColumns(ctx context.Context, oid uint32, v *schema.View) error {
	rows, err := p.conn.Query(ctx, `SELECT attname, format_type(atttypid, atttypmod) FROM pg_attribute
		WHERE attrelid = $1 AND attnum > 0 AND NOT attisdropped ORDER BY attnum`, oid)
	if err != nil {
		return err
	}
	defer rows.Close()
	v.Columns = []schema.ViewColumn{}
	for rows.Next() {
		var c schema.ViewColumn
		if err := rows.Scan(&c.Name, &c.Type); err != nil {
			return err
		}
		v.Columns = append(v.Columns, c)
	}
	return rows.Err()
}

// introspectViewUses reads the tables and views a view uses, and which of their
// columns, from pg_depend: a view's rewrite rule depends on each relation it uses, and
// on each column of it that it uses.
func (p *PostgresProvider) introspectViewUses(ctx context.Context, oid uint32, v *schema.View) error {
	rows, err := p.conn.Query(ctx,
		`SELECT rn.nspname, rc.relname,
		        ARRAY(SELECT a.attname FROM pg_depend d2
		              JOIN pg_attribute a ON a.attrelid = d2.refobjid AND a.attnum = d2.refobjsubid
		              WHERE d2.classid = 'pg_rewrite'::regclass AND d2.objid = r.oid
		                AND d2.refclassid = 'pg_class'::regclass AND d2.refobjid = rc.oid AND d2.refobjsubid > 0
		              ORDER BY a.attnum)
		 FROM pg_rewrite r
		 JOIN pg_depend d ON d.classid = 'pg_rewrite'::regclass AND d.objid = r.oid
		                 AND d.refclassid = 'pg_class'::regclass
		 JOIN pg_class rc ON rc.oid = d.refobjid
		 JOIN pg_namespace rn ON rn.oid = rc.relnamespace
		 WHERE r.ev_class = $1 AND rc.oid <> $1
		 GROUP BY r.oid, rn.nspname, rc.oid, rc.relname
		 ORDER BY 1, 2`, oid)
	if err != nil {
		return err
	}
	defer rows.Close()
	v.Uses = []schema.ViewDependency{}
	for rows.Next() {
		var dep schema.ViewDependency
		if err := rows.Scan(&dep.SchemaName, &dep.Name, &dep.Columns); err != nil {
			return err
		}
		if dep.Columns == nil {
			dep.Columns = []string{}
		}
		v.Uses = append(v.Uses, dep)
	}
	return rows.Err()
}

func (p *PostgresProvider) introspectEnums(ctx context.Context, schemaName string) ([]*schema.Enum, error) {
	rows, err := p.conn.Query(ctx,
		`SELECT t.typname, e.enumlabel
		 FROM pg_type t
		 JOIN pg_enum e ON e.enumtypid = t.oid
		 JOIN pg_namespace n ON n.oid = t.typnamespace
		 WHERE n.nspname = $1
		 ORDER BY t.typname, e.enumsortorder`, schemaName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var enums []*schema.Enum
	for rows.Next() {
		var name, label string
		if err := rows.Scan(&name, &label); err != nil {
			return nil, err
		}
		if len(enums) == 0 || enums[len(enums)-1].Name != name {
			enums = append(enums, &schema.Enum{Name: name, SchemaName: schemaName})
		}
		e := enums[len(enums)-1]
		e.Values = append(e.Values, label)
	}

	return enums, rows.Err()
}

func (p *PostgresProvider) introspectTables(ctx context.Context, schemaName string, enumNames map[string]bool, warnings *[]string) ([]*schema.Table, error) {
	rows, err := p.conn.Query(ctx,
		`SELECT table_name FROM information_schema.tables
		 WHERE table_schema = $1 AND table_type = 'BASE TABLE'
		 ORDER BY table_name`, schemaName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var tables []*schema.Table
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		tables = append(tables, &schema.Table{
			Name:       name,
			SchemaName: schemaName,
		})
	}

	// Fill in columns, indexes, FKs, PKs and checks for each table
	for _, table := range tables {
		if err := p.introspectColumns(ctx, table, enumNames, warnings); err != nil {
			return nil, fmt.Errorf("columns for %s.%s: %w", schemaName, table.Name, err)
		}
		if err := p.introspectPrimaryKey(ctx, table); err != nil {
			return nil, fmt.Errorf("primary key for %s.%s: %w", schemaName, table.Name, err)
		}
		uniqueConstraints, err := p.introspectUniqueColumns(ctx, table)
		if err != nil {
			return nil, fmt.Errorf("unique constraints for %s.%s: %w", schemaName, table.Name, err)
		}
		if err := p.introspectIndexes(ctx, table, uniqueConstraints, warnings); err != nil {
			return nil, fmt.Errorf("indexes for %s.%s: %w", schemaName, table.Name, err)
		}
		if err := p.introspectForeignKeys(ctx, table); err != nil {
			return nil, fmt.Errorf("foreign keys for %s.%s: %w", schemaName, table.Name, err)
		}
		if err := p.introspectChecks(ctx, table); err != nil {
			return nil, fmt.Errorf("check constraints for %s.%s: %w", schemaName, table.Name, err)
		}
	}

	return tables, nil
}

func (p *PostgresProvider) introspectColumns(ctx context.Context, table *schema.Table, enumNames map[string]bool, warnings *[]string) error {
	// format_type gives the full type (integer[], numeric(10,2), interval, extension
	// types), where information_schema only says ARRAY or USER-DEFINED.
	rows, err := p.conn.Query(ctx,
		`SELECT a.attname,
		        format_type(a.atttypid, a.atttypmod),
		        t.typtype = 'e',
		        tn.nspname, t.typname,
		        a.attnotnull,
		        pg_get_expr(d.adbin, d.adrelid),
		        a.attidentity::text,
		        a.attgenerated::text,
		        col_description(a.attrelid, a.attnum),
		        EXISTS (SELECT 1 FROM pg_depend ds
		                JOIN pg_depend dd ON dd.classid = 'pg_attrdef'::regclass AND dd.objid = d.oid
		                 AND dd.refclassid = 'pg_class'::regclass AND dd.refobjid = ds.objid
		                WHERE ds.classid = 'pg_class'::regclass AND ds.refclassid = 'pg_class'::regclass
		                  AND ds.refobjid = a.attrelid AND ds.refobjsubid = a.attnum AND ds.deptype = 'a'
		                  AND (SELECT count(*) FROM pg_depend du WHERE du.classid = 'pg_attrdef'::regclass
		                       AND du.refclassid = 'pg_class'::regclass AND du.refobjid = ds.objid) = 1)
		 FROM pg_attribute a
		 JOIN pg_class c ON c.oid = a.attrelid
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 JOIN pg_type t ON t.oid = a.atttypid
		 JOIN pg_namespace tn ON tn.oid = t.typnamespace
		 LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
		 WHERE n.nspname = $1 AND c.relname = $2 AND a.attnum > 0 AND NOT a.attisdropped
		 ORDER BY a.attnum`, table.SchemaName, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			colName, formatted     string
			isEnum                 bool
			typeSchema, typeName   string
			notNull                bool
			colDefault             *string
			identity, generatedCol string
			comment                *string
			ownSequence            bool // its default reads from a sequence the column owns
		)

		if err := rows.Scan(&colName, &formatted, &isEnum, &typeSchema, &typeName,
			&notNull, &colDefault, &identity, &generatedCol, &comment, &ownSequence); err != nil {
			return err
		}

		col := &schema.Column{
			Name:    colName,
			NotNull: notNull,
			Comment: comment,
		}

		switch identity {
		case "a":
			generated := "always"
			col.Generated = &generated
		case "d":
			generated := "by_default"
			col.Generated = &generated
		}

		// A computed column's expression is stored like a default.
		switch {
		case generatedCol == "s" && colDefault != nil:
			expr := schema.NormalizeCheckExpr(*colDefault)
			col.Computed, col.Stored = &expr, true
			colDefault = nil
		case generatedCol != "":
			// Virtual (PostgreSQL 18), which cadabra doesn't declare on PostgreSQL. Don't
			// pass the expression off as a default.
			*warnings = append(*warnings, fmt.Sprintf(
				"column %q of table %q is a virtual generated column (GENERATED ALWAYS AS (%s) VIRTUAL); "+
					"cadabra can only declare stored ones on PostgreSQL, so it is written as a plain column",
				colName, table.Name, ptrStr(colDefault)))
			colDefault = nil
		}

		switch {
		case colDefault != nil && IsSerialType(*colDefault) && ownSequence &&
			(formatted == "integer" || formatted == "bigint" || formatted == "smallint"):
			// A serial column: its default reads from the sequence it owns, which no other
			// default reads from. A default that reads from another sequence, such as a
			// declared one, or from one other columns share, is read as written.
			switch formatted {
			case "integer":
				col.Type = schema.ColumnType{Generic: "serial"}
			case "bigint":
				col.Type = schema.ColumnType{Generic: "bigserial"}
			default:
				smallserial := "smallserial"
				col.Type = schema.ColumnType{Native: &smallserial}
			}
		case isEnum && enumNames[typeSchema+"."+typeName]:
			// An enum of the inspected schemas. One in another schema stays native.
			col.Type = schema.ColumnType{Generic: "enum." + typeName}
			if typeSchema != "public" {
				col.Type.EnumSchema = typeSchema
			}
			col.Default = normalizedDefault(colDefault)
		default:
			col.Type = ReverseMapType(formatted)
			col.Default = normalizedDefault(colDefault)
		}

		table.Columns = append(table.Columns, col)
	}

	return rows.Err()
}

// normalizedDefault removes the casts PostgreSQL adds to defaults, e.g. 'active'::user_status.
func normalizedDefault(def *string) *string {
	if def == nil {
		return nil
	}
	normalized := schema.NormalizeDefault(*def)
	return &normalized
}

func (p *PostgresProvider) introspectPrimaryKey(ctx context.Context, table *schema.Table) error {
	rows, err := p.conn.Query(ctx,
		`SELECT con.conname, a.attname
		 FROM pg_constraint con
		 JOIN pg_class rel ON rel.oid = con.conrelid
		 JOIN pg_namespace n ON n.oid = rel.relnamespace
		 CROSS JOIN LATERAL unnest(con.conkey) WITH ORDINALITY AS k(attnum, ord)
		 JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.attnum
		 WHERE con.contype = 'p' AND n.nspname = $1 AND rel.relname = $2
		 ORDER BY k.ord`, table.SchemaName, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var conName, colName string
		if err := rows.Scan(&conName, &colName); err != nil {
			return err
		}
		table.PrimaryKeyName = conName
		table.PrimaryKey = append(table.PrimaryKey, colName)

		// Mark the column as primary key
		for _, col := range table.Columns {
			if col.Name == colName {
				col.PrimaryKey = true
			}
		}
	}

	return rows.Err()
}

// introspectUniqueColumns marks columns that have a single-column UNIQUE constraint
// (what `unique = true` creates) and returns the constraint names, so the index that
// backs each constraint is not also reported as a separate index.
func (p *PostgresProvider) introspectUniqueColumns(ctx context.Context, table *schema.Table) (map[string]bool, error) {
	rows, err := p.conn.Query(ctx,
		`SELECT con.conname, a.attname
		 FROM pg_constraint con
		 JOIN pg_class rel ON rel.oid = con.conrelid
		 JOIN pg_namespace n ON n.oid = rel.relnamespace
		 JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = con.conkey[1]
		 WHERE con.contype = 'u' AND cardinality(con.conkey) = 1
		   AND n.nspname = $1 AND rel.relname = $2`, table.SchemaName, table.Name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	names := make(map[string]bool)
	for rows.Next() {
		var conName, colName string
		if err := rows.Scan(&conName, &colName); err != nil {
			return nil, err
		}
		names[conName] = true
		for _, col := range table.Columns {
			if col.Name == colName {
				col.Unique = true
				col.UniqueName = conName
			}
		}
	}

	return names, rows.Err()
}

func (p *PostgresProvider) introspectChecks(ctx context.Context, table *schema.Table) error {
	rows, err := p.conn.Query(ctx,
		`SELECT con.conname, pg_get_constraintdef(con.oid)
		 FROM pg_constraint con
		 JOIN pg_class rel ON rel.oid = con.conrelid
		 JOIN pg_namespace n ON n.oid = rel.relnamespace
		 WHERE con.contype = 'c' AND n.nspname = $1 AND rel.relname = $2
		 ORDER BY con.conname`, table.SchemaName, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var name, def string
		if err := rows.Scan(&name, &def); err != nil {
			return err
		}
		// pg_get_constraintdef returns e.g. CHECK ((total >= (0)::numeric))
		table.Checks = append(table.Checks, &schema.Check{
			Name: name,
			Expr: schema.NormalizeCheckExpr(def),
		})
	}

	return rows.Err()
}

func (p *PostgresProvider) introspectIndexes(ctx context.Context, table *schema.Table, skip map[string]bool, warnings *[]string) error {
	// Column names come from the catalog rather than from parsing pg_get_indexdef, so
	// names that need quoting (embedded quotes, commas, parentheses) come back exactly.
	// The other columns describe features an index block can't declare.
	rows, err := p.conn.Query(ctx,
		`SELECT ic.relname, ix.indisunique, ix.indisprimary, pg_get_indexdef(ix.indexrelid),
		        ARRAY(SELECT a.attname
		              FROM unnest(ix.indkey::int2[]) WITH ORDINALITY AS k(attnum, ord)
		              JOIN pg_attribute a ON a.attrelid = ix.indrelid AND a.attnum = k.attnum
		              WHERE k.ord <= ix.indnkeyatts
		              ORDER BY k.ord),
		        pg_get_expr(ix.indpred, ix.indrelid),
		        am.amname,
		        ix.indexprs IS NOT NULL,
		        ix.indnkeyatts < ix.indnatts,
		        EXISTS (SELECT 1 FROM unnest(ix.indoption::int2[]) AS o(opt) WHERE o.opt <> 0),
		        EXISTS (SELECT 1 FROM unnest(ix.indclass::oid[]) AS c(opc)
		                JOIN pg_opclass oc ON oc.oid = c.opc WHERE NOT oc.opcdefault),
		        EXISTS (SELECT 1 FROM unnest(ix.indcollation::oid[], ix.indkey::int2[]) AS u(coll, attnum)
		                JOIN pg_attribute a ON a.attrelid = ix.indrelid AND a.attnum = u.attnum
		                WHERE u.coll <> a.attcollation),
		        ix.indnullsnotdistinct,
		        COALESCE(con.contype::text, ''),
		        ix.indisvalid
		 FROM pg_index ix
		 JOIN pg_class ic ON ic.oid = ix.indexrelid
		 JOIN pg_am am ON am.oid = ic.relam
		 JOIN pg_class tc ON tc.oid = ix.indrelid
		 JOIN pg_namespace n ON n.oid = tc.relnamespace
		 LEFT JOIN pg_constraint con ON con.conindid = ix.indexrelid AND con.conrelid = ix.indrelid
		                            AND con.contype IN ('p', 'u', 'x')
		 WHERE n.nspname = $1 AND tc.relname = $2
		 ORDER BY ic.relname`, table.SchemaName, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			indexName, indexDef, method, constraint     string
			unique, primary                             bool
			columns                                     []string
			predicate                                   *string
			expression, include, options, opclass, coll bool
			nullsNotDistinct, valid                     bool
		)
		if err := rows.Scan(&indexName, &unique, &primary, &indexDef, &columns, &predicate,
			&method, &expression, &include, &options, &opclass, &coll, &nullsNotDistinct, &constraint, &valid); err != nil {
			return err
		}

		// Skip primary key indexes and indexes that back a column-level UNIQUE constraint
		if primary || skip[indexName] {
			continue
		}

		// Indexes an index block can't declare are left alone: inspect leaves them out,
		// and plan never drops or recreates them.
		var reason string
		switch {
		case expression:
			reason = "it indexes an expression"
		case method != "btree":
			reason = fmt.Sprintf("it uses the %s index method", method)
		case include:
			reason = "it has INCLUDE columns"
		case options:
			reason = "it has DESC or NULLS FIRST/LAST columns"
		case opclass:
			reason = "it uses a non-default operator class"
		case coll:
			reason = "it uses a non-default collation"
		case nullsNotDistinct:
			reason = "it uses NULLS NOT DISTINCT"
		case constraint == "x":
			reason = "it backs an exclusion constraint"
		}
		if reason != "" {
			if table.SkippedIndexes == nil {
				table.SkippedIndexes = map[string]string{}
			}
			table.SkippedIndexes[indexName] = reason
			*warnings = append(*warnings, fmt.Sprintf(
				"index %q on table %q is left out because %s, which cadabra can't declare. "+
					"cadabra will not change or drop it. Definition: %s",
				indexName, table.Name, reason, indexDef))
			continue
		}

		idx := &schema.Index{Name: indexName, Unique: unique, Columns: columns, Constraint: constraint == "u", Invalid: !valid}
		if !valid {
			*warnings = append(*warnings, fmt.Sprintf(
				"index %q on table %q is INVALID: a CREATE INDEX CONCURRENTLY or REINDEX CONCURRENTLY failed and left "+
					"it behind, and PostgreSQL doesn't use it for queries or to enforce uniqueness. It is written as "+
					"declared, and plan drops it and builds it again. Definition: %s",
				indexName, table.Name, indexDef))
		}
		if predicate != nil {
			// pg_get_expr adds casts and parentheses, e.g. ((status)::text <> 'x'::text).
			idx.Where = schema.NormalizeCheckExpr(*predicate)
		}
		table.Indexes = append(table.Indexes, idx)
	}

	return rows.Err()
}

func (p *PostgresProvider) introspectForeignKeys(ctx context.Context, table *schema.Table) error {
	// Read from pg_constraint rather than information_schema: information_schema can
	// only be joined on the constraint name, which is unique per table, not per schema,
	// and doesn't pair up the columns of a multi-column key.
	rows, err := p.conn.Query(ctx,
		`SELECT con.conname, rn.nspname, rc.relname,
		        ARRAY(SELECT a.attname
		              FROM unnest(con.conkey) WITH ORDINALITY AS k(attnum, ord)
		              JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.attnum
		              ORDER BY k.ord),
		        ARRAY(SELECT a.attname
		              FROM unnest(con.confkey) WITH ORDINALITY AS k(attnum, ord)
		              JOIN pg_attribute a ON a.attrelid = con.confrelid AND a.attnum = k.attnum
		              ORDER BY k.ord),
		        con.confdeltype::text, con.confupdtype::text
		 FROM pg_constraint con
		 JOIN pg_class c ON c.oid = con.conrelid
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 JOIN pg_class rc ON rc.oid = con.confrelid
		 JOIN pg_namespace rn ON rn.oid = rc.relnamespace
		 WHERE con.contype = 'f' AND n.nspname = $1 AND c.relname = $2
		 ORDER BY con.conname`,
		table.SchemaName, table.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var (
			name, refSchema, refTable string
			columns, refColumns       []string
			onDelete, onUpdate        string
		)
		if err := rows.Scan(&name, &refSchema, &refTable, &columns, &refColumns, &onDelete, &onUpdate); err != nil {
			return err
		}
		if refSchema == table.SchemaName {
			refSchema = "" // the default
		}
		table.ForeignKeys = append(table.ForeignKeys, &schema.ForeignKey{
			Name:       name,
			Columns:    columns,
			References: refTable,
			RefSchema:  refSchema,
			RefColumns: refColumns,
			OnDelete:   fkActionName(onDelete),
			OnUpdate:   fkActionName(onUpdate),
		})
	}

	return rows.Err()
}

// fkActionName converts pg_constraint's confdeltype/confupdtype code to the action
// name used in schema files. NO ACTION, the default, is "".
func fkActionName(code string) string {
	switch code {
	case "c":
		return "cascade"
	case "n":
		return "set null"
	case "d":
		return "set default"
	case "r":
		return "restrict"
	default:
		return ""
	}
}

// Ensure PostgresProvider uses pgx. This is a compile-time check.
var _ interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
} = (*pgx.Conn)(nil)

// ColumnViews returns the views and materialized views that use a column directly, read
// from pg_depend: a view's rewrite rule depends on each column it uses. Views that use
// those views depend on the column through them, and are not listed.
func (p *PostgresProvider) ColumnViews(schemaName, table, column string) ([]string, error) {
	return p.dependentViews(schemaName, table, column)
}

// TableViews returns the views and materialized views that use any column of a table.
func (p *PostgresProvider) TableViews(schemaName, table string) ([]string, error) {
	return p.dependentViews(schemaName, table, "")
}

// dependentViews returns the views that use a column of a table, or with column "",
// any of its columns or the table itself.
func (p *PostgresProvider) dependentViews(schemaName, table, column string) ([]string, error) {
	rows, err := p.conn.Query(context.Background(),
		`SELECT DISTINCT vn.nspname, v.relname
		 FROM pg_depend d
		 JOIN pg_rewrite r ON r.oid = d.objid
		 JOIN pg_class v ON v.oid = r.ev_class
		 JOIN pg_namespace vn ON vn.oid = v.relnamespace
		 JOIN pg_class t ON t.oid = d.refobjid
		 JOIN pg_namespace tn ON tn.oid = t.relnamespace
		 LEFT JOIN pg_attribute a ON a.attrelid = t.oid AND a.attnum = d.refobjsubid
		 WHERE d.classid = 'pg_rewrite'::regclass AND d.refclassid = 'pg_class'::regclass
		   AND tn.nspname = $1 AND t.relname = $2 AND ($3 = '' OR a.attname = $3) AND v.oid <> t.oid
		 ORDER BY 1, 2`, schemaName, table, column)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var views []string
	for rows.Next() {
		var viewSchema, view string
		if err := rows.Scan(&viewSchema, &view); err != nil {
			return nil, err
		}
		if viewSchema != schemaName {
			view = viewSchema + "." + view
		}
		views = append(views, view)
	}
	return views, rows.Err()
}

// ViewsBlockColumnChanges is true: PostgreSQL refuses to drop a table or column a view
// uses, or to change a column's type.
func (p *PostgresProvider) ViewsBlockColumnChanges() bool { return true }

// viewLockError is a lock timeout while reading a view's definition.
type viewLockError struct {
	view *schema.View
	oid  uint32
	err  error
}

func (e *viewLockError) Error() string { return e.err.Error() }

// explainViewLock turns a lock timeout reading a view into an error naming the tables
// and views it uses that another session holds a lock on that blocks it. It runs after
// introspection's transaction ends, with catalog queries only.
func (p *PostgresProvider) explainViewLock(ctx context.Context, e *viewLockError) error {
	rows, err := p.conn.Query(ctx,
		`SELECT DISTINCT n.nspname, c.relname, l.mode, l.pid
		 FROM pg_rewrite r
		 JOIN pg_depend d ON d.classid = 'pg_rewrite'::regclass AND d.objid = r.oid AND d.refclassid = 'pg_class'::regclass
		 JOIN pg_locks l ON l.relation = d.refobjid AND l.granted AND l.pid <> pg_backend_pid()
		 JOIN pg_class c ON c.oid = d.refobjid
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE r.ev_class = $1 AND l.mode = 'AccessExclusiveLock'
		 ORDER BY 1, 2`, e.oid)
	var holders []string
	if err == nil {
		for rows.Next() {
			var schemaName, rel, mode string
			var pid int
			if rows.Scan(&schemaName, &rel, &mode, &pid) == nil {
				holders = append(holders, fmt.Sprintf("%q (%s, held by process %d)", qualifiedName(schemaName, rel), mode, pid))
			}
		}
		rows.Close()
	}
	what := "a table or view it uses"
	if len(holders) > 0 {
		what = strings.Join(holders, ", ")
	}
	return fmt.Errorf("reading the definition of %s %q waited more than %s for a lock on %s, which another session "+
		"holds, as a running ALTER TABLE does. cadabra reads the definitions of views (only in the schemas where your "+
		"files declare views, for plan), which takes a brief ACCESS SHARE lock on what they use. Try again once the "+
		"other session's transaction ends", e.view.Kind(), e.view.Label(), introspectLockTimeout, what)
}

func qualifiedName(schemaName, name string) string {
	if schemaName == "public" {
		return name
	}
	return schemaName + "." + name
}
