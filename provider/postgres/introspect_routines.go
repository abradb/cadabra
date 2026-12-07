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
		// A function with OUT arguments returns a record of them, which its result
		// gives only as record, or SETOF record when it returns a set.
		if !f.Procedure && (!f.HasOutArgs() || retset) {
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
// functions, each with the table or view it belongs to. The copy of a partitioned
// table's trigger on each partition is left out, as it goes with the parent's trigger,
// which is listed. It runs catalog queries only.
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
		   AND NOT (tg.tgparentid <> 0 AND EXISTS (SELECT 1 FROM pg_depend pd
		            WHERE pd.classid = 'pg_trigger'::regclass AND pd.objid = tg.tgparentid
		              AND pd.refclassid = 'pg_proc'::regclass AND pd.refobjid = fn.oid))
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

// Bits of pg_trigger.tgtype.
const (
	triggerRow      = 1
	triggerBefore   = 2
	triggerInsert   = 4
	triggerDelete   = 8
	triggerUpdate   = 16
	triggerTruncate = 32
	triggerInstead  = 64
)

// introspectTriggers reads the triggers of the tables and views of a schema from
// pg_trigger, and adds them to those of s. The WHEN condition is read from
// pg_get_triggerdef, which deparses what the catalog stores. Internal triggers (of
// foreign keys), constraint triggers and the copies a partitioned table's trigger has
// on its partitions are left out.
func (p *PostgresProvider) introspectTriggers(ctx context.Context, schemaName string, s *schema.Schema) error {
	tables := map[string]*[]*schema.Trigger{}
	for _, t := range s.Tables {
		if t.SchemaName == schemaName {
			tables[t.Name] = &t.Triggers
		}
	}
	for _, v := range s.Views {
		if v.SchemaName == schemaName && !v.Materialized {
			tables[v.Name] = &v.Triggers
		}
	}
	rows, err := p.conn.Query(ctx,
		`SELECT c.relname, t.tgname, t.tgtype, t.tgenabled::text, t.tgargs, t.tgnargs,
		        ARRAY(SELECT a.attname FROM unnest(t.tgattr::int2[]) WITH ORDINALITY AS u(num, ord)
		              JOIN pg_attribute a ON a.attrelid = t.tgrelid AND a.attnum = u.num ORDER BY u.ord),
		        COALESCE(t.tgoldtable::text, ''), COALESCE(t.tgnewtable::text, ''), fn.nspname, f.proname,
		        CASE WHEN t.tgqual IS NOT NULL THEN pg_get_triggerdef(t.oid, true) ELSE '' END,
		        t.tgconstraint <> 0
		 FROM pg_trigger t
		 JOIN pg_class c ON c.oid = t.tgrelid
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 JOIN pg_proc f ON f.oid = t.tgfoid
		 JOIN pg_namespace fn ON fn.oid = f.pronamespace
		 WHERE n.nspname = $1 AND NOT t.tgisinternal AND t.tgparentid = 0
		 ORDER BY c.relname, t.tgname`, schemaName)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			relname, name, enabled, oldTable, newTable, fnSchema, fnName, def string
			tgtype                                                            int16
			args                                                              []byte
			nargs                                                             int16
			columns                                                           []string
			constraint                                                        bool
		)
		if err := rows.Scan(&relname, &name, &tgtype, &enabled, &args, &nargs, &columns, &oldTable, &newTable,
			&fnSchema, &fnName, &def, &constraint); err != nil {
			return err
		}
		list := tables[relname]
		label := fmt.Sprintf("trigger %q of %q", name, qualifiedName(schemaName, relname))
		switch {
		case list == nil:
			continue // a table cadabra doesn't read, such as a partition
		case constraint:
			s.Warnings = append(s.Warnings, fmt.Sprintf("%s is a constraint trigger, which cadabra can't declare, so it is "+
				"left out. plan and apply never drop or change it", label))
			continue
		}
		t := &schema.Trigger{Name: name, ForEach: "statement", Columns: columns, OldTable: oldTable, NewTable: newTable,
			FunctionSchema: fnSchema, FunctionName: fnName}
		switch {
		case tgtype&triggerInstead != 0:
			t.Timing = "instead of"
		case tgtype&triggerBefore != 0:
			t.Timing = "before"
		default:
			t.Timing = "after"
		}
		if tgtype&triggerRow != 0 {
			t.ForEach = "row"
		}
		for _, e := range []struct {
			bit  int16
			name string
		}{{triggerInsert, "insert"}, {triggerDelete, "delete"}, {triggerUpdate, "update"}, {triggerTruncate, "truncate"}} {
			if tgtype&e.bit != 0 {
				t.Events = append(t.Events, e.name)
			}
		}
		if len(t.Columns) == 0 {
			t.Columns = nil
		}
		if nargs > 0 {
			t.Args = strings.Split(strings.TrimSuffix(string(args), "\x00"), "\x00")
		}
		if def != "" {
			t.When = triggerWhen(def)
		}
		if enabled == "D" {
			s.Warnings = append(s.Warnings, fmt.Sprintf("%s is disabled, which cadabra can't declare. A plan that replaces "+
				"it enables it", label))
		}
		*list = append(*list, t)
	}
	return rows.Err()
}

// triggerWhen returns the WHEN condition of a trigger definition as pg_get_triggerdef
// writes it, without the parentheses around it: CREATE TRIGGER ... FOR EACH ROW WHEN
// (cond) EXECUTE FUNCTION ...
func triggerWhen(def string) string {
	i := strings.Index(def, " WHEN (")
	if i < 0 {
		return ""
	}
	start := i + len(" WHEN (")
	depth := 1
	var quote byte
	for j := start; j < len(def); j++ {
		c := def[j]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '(':
			depth++
		case c == ')':
			depth--
			if depth == 0 {
				return strings.TrimSpace(def[start:j])
			}
		}
	}
	return ""
}

// RelationTriggers returns the names of the triggers on a table or view, apart from
// internal ones. It runs catalog queries only.
func (p *PostgresProvider) RelationTriggers(schemaName, name string) ([]string, error) {
	rows, err := p.conn.Query(context.Background(),
		`SELECT t.tgname FROM pg_trigger t
		 JOIN pg_class c ON c.oid = t.tgrelid
		 JOIN pg_namespace n ON n.oid = c.relnamespace
		 WHERE n.nspname = $1 AND c.relname = $2 AND NOT t.tgisinternal
		 ORDER BY 1`, schemaName, name)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
