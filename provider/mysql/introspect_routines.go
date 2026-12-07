package mysql

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// ReadRoutinesIn limits the functions and procedures Introspect reads to those of the
// schemas routines ("public" for the db block's database), and the triggers to those of
// the schemas triggers; nil, the default, reads them in every schema it reads.
func (p *MySQLProvider) ReadRoutinesIn(routines, triggers []string) {
	p.routineSchemas, p.triggerSchemas = p.labelSet(routines), p.labelSet(triggers)
}

func (p *MySQLProvider) labelSet(schemas []string) map[string]bool {
	if schemas == nil {
		return nil
	}
	out := map[string]bool{}
	for _, s := range schemas {
		if s == p.database {
			s = "public"
		}
		out[s] = true
	}
	return out
}

// routineKinds are the ROUTINE_TYPE values Introspect reads.
var routineKinds = map[string]bool{"FUNCTION": true, "PROCEDURE": true}

// introspectRoutines reads the functions and procedures of a database from
// information_schema: the body as MySQL stores it (the text written), the parameters,
// and the characteristics, with the definer, comment and sql_mode a replace keeps or
// warns about. A routine whose body the user can't read (it needs SHOW_ROUTINE, or to be
// its definer) is written with an empty body, with a warning.
func (p *MySQLProvider) introspectRoutines(db *sql.DB, database, schemaLabel string, s *schema.Schema) error {
	var defaultCharset string
	_ = db.QueryRow(`SELECT DEFAULT_CHARACTER_SET_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = ?`,
		database).Scan(&defaultCharset)
	rows, err := db.Query(
		`SELECT ROUTINE_NAME, ROUTINE_TYPE, COALESCE(DTD_IDENTIFIER, ''), ROUTINE_DEFINITION, IS_DETERMINISTIC,
		        SQL_DATA_ACCESS, SECURITY_TYPE, DEFINER, ROUTINE_COMMENT, SQL_MODE
		 FROM information_schema.ROUTINES
		 WHERE ROUTINE_SCHEMA = ?
		 ORDER BY ROUTINE_TYPE, ROUTINE_NAME`, database)
	if err != nil {
		return err
	}
	var routines []*schema.Function
	byKey := map[string]*schema.Function{}
	for rows.Next() {
		var (
			name, kind, returns, deterministic, access, security, definer, comment, mode string
			body                                                                         sql.NullString
		)
		if err := rows.Scan(&name, &kind, &returns, &body, &deterministic, &access, &security, &definer, &comment, &mode); err != nil {
			rows.Close()
			return err
		}
		if !routineKinds[kind] {
			continue
		}
		f := &schema.Function{Name: name, SchemaName: schemaLabel, Procedure: kind == "PROCEDURE", Body: body.String,
			Deterministic: deterministic == "YES", Security: strings.ToLower(security), Definer: definer, Comment: comment,
			SQLMode: mode}
		if !f.Procedure {
			f.Returns = returns
		}
		if a := strings.ToLower(access); a != "contains sql" {
			f.DataAccess = a
		}
		f.BodyUnreadable = !body.Valid
		if !body.Valid {
			s.Warnings = append(s.Warnings, fmt.Sprintf("the body of %s %q can't be read (it needs the SHOW_ROUTINE "+
				"privilege, or to be its definer), so it is written empty", f.Kind(), f.Label("mysql")))
		}
		routines = append(routines, f)
		byKey[strings.ToLower(kind)+"\x00"+name] = f
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	params, err := db.Query(
		`SELECT SPECIFIC_NAME, ROUTINE_TYPE, COALESCE(PARAMETER_MODE, ''), COALESCE(PARAMETER_NAME, ''), DTD_IDENTIFIER,
		        COALESCE(CHARACTER_SET_NAME, '')
		 FROM information_schema.PARAMETERS
		 WHERE SPECIFIC_SCHEMA = ? AND ORDINAL_POSITION > 0
		 ORDER BY ROUTINE_TYPE, SPECIFIC_NAME, ORDINAL_POSITION`, database)
	if err != nil {
		return err
	}
	defer params.Close()
	for params.Next() {
		var name, kind, mode, param, typ, charset string
		if err := params.Scan(&name, &kind, &mode, &param, &typ, &charset); err != nil {
			return err
		}
		f := byKey[strings.ToLower(kind)+"\x00"+name]
		if f == nil {
			continue
		}
		if charset != "" && charset != defaultCharset {
			typ += " CHARSET " + charset
		}
		a := schema.FunctionArg{Name: param, Type: typ}
		if m := strings.ToLower(mode); m == "out" || m == "inout" {
			a.Mode = m
		}
		f.Args = append(f.Args, a)
	}
	if err := params.Err(); err != nil {
		return err
	}
	s.Functions = append(s.Functions, routines...)
	return nil
}

// introspectTriggers reads the triggers of a database's tables from
// information_schema, with the body as MySQL stores it (the text written), and adds them
// to those tables of s. They are read in the order MySQL runs triggers of the same
// timing and event (ACTION_ORDER), which creating them in that order keeps.
func (p *MySQLProvider) introspectTriggers(db *sql.DB, database, schemaLabel string, s *schema.Schema) error {
	tables := map[string]*schema.Table{}
	for _, t := range s.Tables {
		if t.SchemaName == schemaLabel {
			tables[t.Name] = t
		}
	}
	rows, err := db.Query(
		`SELECT EVENT_OBJECT_TABLE, TRIGGER_NAME, ACTION_TIMING, EVENT_MANIPULATION, ACTION_STATEMENT, DEFINER, SQL_MODE
		 FROM information_schema.TRIGGERS
		 WHERE TRIGGER_SCHEMA = ?
		 ORDER BY EVENT_OBJECT_TABLE, ACTION_TIMING, EVENT_MANIPULATION, ACTION_ORDER`, database)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var table, name, timing, event, body, definer, mode string
		if err := rows.Scan(&table, &name, &timing, &event, &body, &definer, &mode); err != nil {
			return err
		}
		t := tables[table]
		if t == nil {
			continue
		}
		t.Triggers = append(t.Triggers, &schema.Trigger{Name: name, Timing: strings.ToLower(timing),
			Events: []string{strings.ToLower(event)}, ForEach: "row", Body: body, Definer: definer, SQLMode: mode})
	}
	return rows.Err()
}
