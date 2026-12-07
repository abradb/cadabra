package postgres

import (
	"context"
	"fmt"
	"strings"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

// ReadRoutinesIn limits the functions and procedures Introspect reads to those of the
// schemas routines, and the triggers to those of the schemas triggers; nil, the default,
// reads them in every schema it reads.
func (p *PostgresProvider) ReadRoutinesIn(routines, triggers []string) {
	p.routineSchemas, p.triggerSchemas = schemaSet(routines), schemaSet(triggers)
}

func schemaSet(schemas []string) map[string]bool {
	if schemas == nil {
		return nil
	}
	out := map[string]bool{}
	for _, s := range schemas {
		out[s] = true
	}
	return out
}

// routineKinds are the kinds of pg_proc rows Introspect reads: functions, procedures,
// and window functions, which are skipped with a warning. Aggregates are not functions
// cadabra manages.
var routineKinds = []string{"f", "p", "w"}

// introspectFunctions reads the functions of a schema from the catalog: the body as
// PostgreSQL stores it (prosrc, the text written), the arguments and result as
// format_type writes their types, and the attributes. Nothing is rendered by creating
// anything. Functions that belong to an extension are left out, as the extension
// manages them. Those cadabra can't declare (SQL-standard bodies, window functions, C)
// are recorded in s.SkippedRoutines, so they are never dropped or changed.
func (p *PostgresProvider) introspectFunctions(ctx context.Context, schemaName string, s *schema.Schema) error {
	rows, err := p.conn.Query(ctx,
		`SELECT p.proname, p.prokind::text, l.lanname, COALESCE(p.prosrc, ''), p.prosqlbody IS NOT NULL,
		        pg_get_function_identity_arguments(p.oid), COALESCE(pg_get_function_result(p.oid), ''),
		        p.provolatile::text, p.proisstrict, p.prosecdef, p.proleakproof, p.proparallel::text,
		        p.procost, p.prorows, p.proretset, COALESCE(p.proconfig, '{}'::text[]),
		        COALESCE(p.proargnames, '{}'::text[]), COALESCE(p.proargmodes::text[], '{}'::text[]),
		        ARRAY(SELECT format_type(t.oid, NULL)
		              FROM unnest(COALESCE(p.proallargtypes, p.proargtypes::oid[])) WITH ORDINALITY AS t(oid, n)
		              ORDER BY t.n),
		        ARRAY(SELECT COALESCE(pg_get_function_arg_default(p.oid, i), '')
		              FROM generate_series(1, COALESCE(array_length(p.proallargtypes, 1), p.pronargs)) AS i ORDER BY i),
		        pg_get_userbyid(p.proowner), p.prosupport <> 0, COALESCE(array_length(p.protrftypes, 1), 0) > 0
		 FROM pg_proc p
		 JOIN pg_namespace n ON n.oid = p.pronamespace
		 JOIN pg_language l ON l.oid = p.prolang
		 WHERE n.nspname = $1 AND p.prokind = ANY($2)
		   AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.classid = 'pg_proc'::regclass
		                   AND d.objid = p.oid AND d.deptype = 'e')
		 ORDER BY p.proname, 6`, schemaName, routineKinds)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			name, kind, lang, src, identity, result, volatile, parallel, owner string
			atomic, strict, secdef, leakproof, retset, support, transform      bool
			cost, prorows                                                      float32
			config, argNames, argModes, argTypes, argDefaults                  []string
		)
		if err := rows.Scan(&name, &kind, &lang, &src, &atomic, &identity, &result, &volatile, &strict, &secdef,
			&leakproof, &parallel, &cost, &prorows, &retset, &config, &argNames, &argModes, &argTypes, &argDefaults,
			&owner, &support, &transform); err != nil {
			return err
		}
		f := &schema.Function{Name: name, SchemaName: schemaName, Procedure: kind == "p", Language: lang, Body: src,
			Strict: strict, Leakproof: leakproof, Owner: owner, IdentityArgs: identity}
		f.Volatility = map[string]string{"i": "immutable", "s": "stable"}[volatile]
		f.Parallel = map[string]string{"s": "safe", "r": "restricted"}[parallel]
		if secdef {
			f.Security = "definer"
		}
		for i, t := range argTypes {
			mode := "i"
			if i < len(argModes) {
				mode = argModes[i]
			}
			if mode == "t" {
				continue // a column of RETURNS TABLE, which the result gives
			}
			a := schema.FunctionArg{Type: t, Mode: map[string]string{"o": "out", "b": "inout", "v": "variadic"}[mode]}
			if i < len(argNames) {
				a.Name = argNames[i]
			}
			if i < len(argDefaults) && argDefaults[i] != "" {
				def := argDefaults[i]
				a.Default = &def
			}
			f.Args = append(f.Args, a)
		}
		if !f.Procedure && !f.HasOutArgs() {
			f.Returns = result
		}
		for _, c := range config {
			k, v, _ := strings.Cut(c, "=")
			if f.Set == nil {
				f.Set = map[string]string{}
			}
			f.Set[k] = v
		}
		label := fmt.Sprintf("%s %q", f.Kind(), f.Label("postgres"))
		var skip string
		switch {
		case atomic:
			skip = "it has an SQL-standard body (BEGIN ATOMIC or RETURN), which cadabra can't declare"
		case kind == "w":
			skip = "it is a window function, which cadabra can't declare"
		case lang == "c" || lang == "internal":
			skip = fmt.Sprintf("it is written in %s, whose body names compiled code", lang)
		}
		if skip != "" {
			if s.SkippedRoutines == nil {
				s.SkippedRoutines = map[string]string{}
			}
			s.SkippedRoutines[schema.FunctionKey("postgres", f)] = skip
			s.Warnings = append(s.Warnings, fmt.Sprintf("%s is left out: %s. plan and apply never drop or change it", label, skip))
			continue
		}
		defaultCost, defaultRows := float32(100), float32(0)
		if retset {
			defaultRows = 1000
		}
		var left []string
		if cost != defaultCost {
			left = append(left, fmt.Sprintf("COST %g", cost))
		}
		if prorows != defaultRows {
			left = append(left, fmt.Sprintf("ROWS %g", prorows))
		}
		if support {
			left = append(left, "SUPPORT")
		}
		if transform {
			left = append(left, "TRANSFORM")
		}
		if len(left) > 0 {
			s.Warnings = append(s.Warnings, fmt.Sprintf("%s has %s, which cadabra can't declare, so it is left out. A plan "+
				"that replaces the %s or creates it again resets it", label, strings.Join(left, ", "), f.Kind()))
		}
		s.Functions = append(s.Functions, f)
	}
	return rows.Err()
}

// FunctionDependents returns the objects that depend on current function f, read from
// pg_depend: triggers, views, column defaults, constraints, indexes and other
// functions, each with the table or view it belongs to. It runs catalog queries only.
func (p *PostgresProvider) FunctionDependents(f *schema.Function) ([]provider.Dependent, error) {
	rows, err := p.conn.Query(context.Background(),
		`WITH fn AS (
		   SELECT p.oid FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		   WHERE n.nspname = $1 AND p.proname = $2 AND pg_get_function_identity_arguments(p.oid) = $3
		 )
		 SELECT DISTINCT pg_describe_object(d.classid, d.objid, d.objsubid),
		        COALESCE(rn.nspname, ''), COALESCE(r.relname, ''), COALESCE(a.attname, ''),
		        COALESCE(tg.tgname, ''), COALESCE(r.relkind IN ('v', 'm') AND d.classid = 'pg_rewrite'::regclass, false),
		        COALESCE(dn.nspname || '.' || dp.proname, '')
		 FROM fn
		 JOIN pg_depend d ON d.refclassid = 'pg_proc'::regclass AND d.refobjid = fn.oid AND d.deptype = 'n'
		 LEFT JOIN pg_trigger tg ON d.classid = 'pg_trigger'::regclass AND tg.oid = d.objid
		 LEFT JOIN pg_proc dp ON d.classid = 'pg_proc'::regclass AND dp.oid = d.objid
		 LEFT JOIN pg_namespace dn ON dn.oid = dp.pronamespace
		 LEFT JOIN LATERAL (SELECT
		     CASE d.classid
		       WHEN 'pg_class'::regclass THEN COALESCE((SELECT i.indrelid FROM pg_index i WHERE i.indexrelid = d.objid), d.objid)
		       WHEN 'pg_rewrite'::regclass THEN (SELECT w.ev_class FROM pg_rewrite w WHERE w.oid = d.objid)
		       WHEN 'pg_attrdef'::regclass THEN (SELECT ad.adrelid FROM pg_attrdef ad WHERE ad.oid = d.objid)
		       WHEN 'pg_constraint'::regclass THEN (SELECT c.conrelid FROM pg_constraint c WHERE c.oid = d.objid)
		       WHEN 'pg_trigger'::regclass THEN tg.tgrelid
		     END AS relid,
		     CASE d.classid
		       WHEN 'pg_class'::regclass THEN d.objsubid
		       WHEN 'pg_attrdef'::regclass THEN (SELECT ad.adnum FROM pg_attrdef ad WHERE ad.oid = d.objid)
		     END AS attnum) o ON true
		 LEFT JOIN pg_class r ON r.oid = o.relid
		 LEFT JOIN pg_namespace rn ON rn.oid = r.relnamespace
		 LEFT JOIN pg_attribute a ON a.attrelid = o.relid AND a.attnum = o.attnum AND o.attnum > 0
		 WHERE NOT (d.classid = 'pg_proc'::regclass AND d.objid = fn.oid)
		 ORDER BY 1`, orPublicSchema(f.SchemaName), f.Name, f.IdentityArgs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []provider.Dependent
	for rows.Next() {
		var d provider.Dependent
		if err := rows.Scan(&d.Description, &d.SchemaName, &d.Relation, &d.Column, &d.Trigger, &d.View, &d.Function); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func orPublicSchema(s string) string {
	if s == "" {
		return "public"
	}
	return s
}

// introspectViewFunctions reads the functions a view uses, by schema.FunctionKey, from
// pg_depend: a view's rewrite rule depends on each function it calls.
func (p *PostgresProvider) introspectViewFunctions(ctx context.Context, oid uint32, v *schema.View) error {
	rows, err := p.conn.Query(ctx,
		`SELECT DISTINCT n.nspname, f.proname, f.prokind = 'p',
		        ARRAY(SELECT format_type(t.oid, NULL)
		              FROM unnest(COALESCE(f.proallargtypes, f.proargtypes::oid[])) WITH ORDINALITY AS t(oid, k) ORDER BY t.k),
		        COALESCE(f.proargmodes::text[], '{}'::text[])
		 FROM pg_rewrite r
		 JOIN pg_depend d ON d.classid = 'pg_rewrite'::regclass AND d.objid = r.oid AND d.refclassid = 'pg_proc'::regclass
		 JOIN pg_proc f ON f.oid = d.refobjid
		 JOIN pg_namespace n ON n.oid = f.pronamespace
		 WHERE r.ev_class = $1`, oid)
	if err != nil {
		return err
	}
	defer rows.Close()
	v.Functions = []string{}
	for rows.Next() {
		var (
			schemaName, name string
			procedure        bool
			types, modes     []string
		)
		if err := rows.Scan(&schemaName, &name, &procedure, &types, &modes); err != nil {
			return err
		}
		f := &schema.Function{Name: name, SchemaName: schemaName, Procedure: procedure}
		for i, t := range types {
			mode := "i"
			if i < len(modes) {
				mode = modes[i]
			}
			if mode == "t" {
				continue
			}
			f.Args = append(f.Args, schema.FunctionArg{Type: t, Mode: map[string]string{"o": "out", "b": "inout", "v": "variadic"}[mode]})
		}
		v.Functions = append(v.Functions, schema.FunctionKey("postgres", f))
	}
	return rows.Err()
}
