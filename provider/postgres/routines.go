package postgres

import (
	"fmt"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// Creating a function runs its language's validator, which with check_function_bodies
// on (the default) checks the body, and for an SQL function, that the tables and
// functions it uses exist. A plan creates functions before the tables whose defaults,
// checks and views may call them, so a function can't count on the tables it uses
// existing yet. As pg_dump does, the plan turns check_function_bodies off for its
// transaction, and once everything is created, turns it on and runs the validator of
// each SQL and PL/pgSQL routine it created or replaced, so a body that doesn't compile
// still fails the apply, which rolls back. It turns it on, rather than back to the
// session's setting, so that the check runs also for a role or database whose default
// is off. Other languages' validators are not run: those of untrusted languages compile
// the body, which can run code (a Perl BEGIN block), so their bodies are checked when
// they are first called, as after a pg_dump restore.
const (
	checkBodiesOff = "SET LOCAL check_function_bodies = off;"
	checkBodiesOn  = "SET LOCAL check_function_bodies = on;"
)

// validators are the languages whose bodies the plan checks after creating them, with
// the function that checks one: the languages every database has.
var validators = map[string]string{
	"sql":     "pg_catalog.fmgr_sql_validator",
	"plpgsql": "pg_catalog.plpgsql_validator",
}

// routineStatements returns the statements that go around a plan's routines: the one
// turning check_function_bodies off, before everything else, and those that check each
// SQL and PL/pgSQL routine the plan creates or replaces, after everything else. Both
// are empty when the plan creates no routine.
func routineStatements(ops []schema.Operation) (before, after []string) {
	for _, op := range ops {
		if op.Type != schema.OpCreateFunction && op.Type != schema.OpReplaceFunction {
			continue
		}
		before = []string{checkBodiesOff}
		if v := validators[strings.ToLower(op.Function.Language)]; v != "" {
			after = append(after, fmt.Sprintf("SELECT %s(%s::pg_catalog.regprocedure::pg_catalog.oid);", v,
				quoteLiteral(routineSignature(op.Function))))
		}
	}
	if len(before) > 0 {
		after = append([]string{checkBodiesOn}, after...)
	}
	return before, after
}

// routineSignature returns a routine's name and input types, as regprocedure reads
// them: without the OUT arguments, which are part of a procedure's identity but not of
// its regprocedure.
func routineSignature(f *schema.Function) string {
	var types []string
	for _, a := range f.Args {
		if a.Mode != "out" {
			types = append(types, a.Type)
		}
	}
	return qualifyTable(f.SchemaName, f.Name) + "(" + strings.Join(types, ", ") + ")"
}

// createFunctionStmt returns CREATE [OR REPLACE] FUNCTION (or PROCEDURE). Names and
// settings are escaped; argument types, defaults, the result type and the body are raw
// SQL, the body in a dollar quote it can't end.
func createFunctionStmt(f *schema.Function, replace bool) (string, error) {
	var b strings.Builder
	b.WriteString("CREATE ")
	if replace {
		b.WriteString("OR REPLACE ")
	}
	b.WriteString(strings.ToUpper(f.Kind()) + " " + qualifyTable(f.SchemaName, f.Name) + "(")
	for i, a := range f.Args {
		if i > 0 {
			b.WriteString(", ")
		}
		if a.Mode != "" {
			b.WriteString(strings.ToUpper(a.Mode) + " ")
		}
		if a.Name != "" {
			b.WriteString(quoteIdent(a.Name) + " ")
		}
		b.WriteString(a.Type)
		if a.Default != nil {
			b.WriteString(" DEFAULT " + *a.Default)
		}
	}
	b.WriteString(")")
	if f.Returns != "" {
		b.WriteString("\nRETURNS " + f.Returns)
	}
	if f.Language == "" {
		return "", fmt.Errorf("%s %q has no language", f.Kind(), f.Name)
	}
	attrs := []string{"LANGUAGE " + quoteIdent(f.Language)}
	switch f.Volatility {
	case "":
	case "stable", "immutable":
		attrs = append(attrs, strings.ToUpper(f.Volatility))
	default:
		return "", fmt.Errorf("volatility %q is not valid", f.Volatility)
	}
	if f.Strict {
		attrs = append(attrs, "STRICT")
	}
	switch f.Security {
	case "":
	case "definer", "invoker":
		attrs = append(attrs, "SECURITY "+strings.ToUpper(f.Security))
	default:
		return "", fmt.Errorf("security %q is not valid", f.Security)
	}
	switch f.Parallel {
	case "":
	case "safe", "restricted":
		attrs = append(attrs, "PARALLEL "+strings.ToUpper(f.Parallel))
	default:
		return "", fmt.Errorf("parallel %q is not valid", f.Parallel)
	}
	if f.Leakproof {
		attrs = append(attrs, "LEAKPROOF")
	}
	b.WriteString("\n" + strings.Join(attrs, " "))
	for _, name := range schema.SettingNames(f.Set) {
		b.WriteString("\nSET " + settingName(name) + " TO " + settingValue(name, f.Set[name]))
	}
	b.WriteString("\nAS " + dollarQuote(f.Body) + ";")
	return b.String(), nil
}

// settingName quotes a setting's name, such as search_path or plpgsql.extra_warnings.
func settingName(name string) string {
	parts := strings.Split(name, ".")
	for i, p := range parts {
		parts[i] = quoteIdent(strings.ToLower(p))
	}
	return strings.Join(parts, ".")
}

// settingValue returns a setting's value as string literals: one per name for a list
// setting such as search_path, as pg_dump writes them.
func settingValue(name, value string) string {
	if !schema.IsListSetting(name) {
		return quoteLiteral(value)
	}
	elems := schema.SplitSetting(value)
	quoted := make([]string, len(elems))
	for i, e := range elems {
		quoted[i] = quoteLiteral(e)
	}
	return strings.Join(quoted, ", ")
}

// dollarQuote quotes a body in a dollar quote whose closing tag doesn't occur in it, so
// nothing in the body can end it.
func dollarQuote(body string) string {
	for i := 0; ; i++ {
		tag := "$$"
		if i > 0 {
			tag = fmt.Sprintf("$body%d$", i)
		}
		if strings.Index(body+tag, tag) == len(body) {
			return tag + body + tag
		}
	}
}

// dropFunctionStmt drops a routine by its identity types. Never CASCADE: plan checks
// for what uses it, and the apply fails if anything is left.
func dropFunctionStmt(f *schema.Function) string {
	var args []string
	for _, a := range f.Args {
		if a.Input(f.Procedure) {
			mode := ""
			if a.Mode != "" {
				mode = strings.ToUpper(a.Mode) + " "
			}
			args = append(args, mode+a.Type)
		}
	}
	return fmt.Sprintf("DROP %s IF EXISTS %s(%s);", strings.ToUpper(f.Kind()), qualifyTable(f.SchemaName, f.Name),
		strings.Join(args, ", "))
}

// createTriggerStmt returns CREATE [OR REPLACE] TRIGGER. Names and arguments are
// escaped; the WHEN condition is raw SQL.
func createTriggerStmt(op schema.Operation) (string, error) {
	t := op.Trigger
	var b strings.Builder
	b.WriteString("CREATE ")
	if op.Type == schema.OpReplaceTrigger {
		b.WriteString("OR REPLACE ")
	}
	b.WriteString("TRIGGER " + quoteIdent(t.Name) + " ")
	switch t.Timing {
	case "before", "after", "instead of":
		b.WriteString(strings.ToUpper(t.Timing))
	default:
		return "", fmt.Errorf("trigger %q: timing %q is not valid", t.Name, t.Timing)
	}
	var events []string
	for _, e := range schema.SortEvents(t.Events) {
		switch e {
		case "update":
			if len(t.Columns) > 0 {
				events = append(events, "UPDATE OF "+quoteCols(t.Columns))
				continue
			}
			fallthrough
		case "insert", "delete", "truncate":
			events = append(events, strings.ToUpper(e))
		default:
			return "", fmt.Errorf("trigger %q: event %q is not valid", t.Name, e)
		}
	}
	b.WriteString(" " + strings.Join(events, " OR ") + " ON " + qualifyTable(op.SchemaName, op.Table))
	if t.OldTable != "" || t.NewTable != "" {
		b.WriteString("\nREFERENCING")
		if t.OldTable != "" {
			b.WriteString(" OLD TABLE AS " + quoteIdent(t.OldTable))
		}
		if t.NewTable != "" {
			b.WriteString(" NEW TABLE AS " + quoteIdent(t.NewTable))
		}
	}
	switch t.ForEach {
	case "row", "statement":
		b.WriteString("\nFOR EACH " + strings.ToUpper(t.ForEach))
	default:
		return "", fmt.Errorf("trigger %q: for_each %q is not valid", t.Name, t.ForEach)
	}
	if t.When != "" {
		closing := ")"
		if strings.Contains(t.When, "--") {
			closing = "\n)" // so a comment at its end can't swallow the parenthesis
		}
		b.WriteString("\nWHEN (" + t.When + closing)
	}
	fn := quoteIdent(t.FunctionName)
	if t.FunctionSchema != "" {
		fn = quoteIdent(t.FunctionSchema) + "." + fn
	}
	args := make([]string, len(t.Args))
	for i, a := range t.Args {
		args[i] = quoteLiteral(a)
	}
	b.WriteString("\nEXECUTE FUNCTION " + fn + "(" + strings.Join(args, ", ") + ");")
	return b.String(), nil
}

// dropTriggerStmt drops a trigger. Nothing depends on a trigger, so it needs no CASCADE.
func dropTriggerStmt(op schema.Operation) string {
	return fmt.Sprintf("DROP TRIGGER IF EXISTS %s ON %s;", quoteIdent(op.Trigger.Name), qualifyTable(op.SchemaName, op.Table))
}
