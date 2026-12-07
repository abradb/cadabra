package mysql

import (
	"fmt"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// MySQL can't replace a routine in place (it has no CREATE OR REPLACE FUNCTION), so a
// changed routine is dropped and created again: a DropFunction and a CreateFunction
// whose OldFunction is the routine dropped. The new routine keeps the old one's definer,
// comment and, unless it declares one, SQL SECURITY, as views do (see viewOptions).

// createRoutineStmt returns CREATE FUNCTION or CREATE PROCEDURE. Names and the comment
// are escaped; argument and result types and the body are raw SQL.
func createRoutineStmt(f, old *schema.Function) (string, error) {
	var b strings.Builder
	b.WriteString("CREATE")
	security, comment := f.Security, ""
	if old != nil {
		if old.Definer != "" {
			definer, err := quoteAccount(old.Definer)
			if err != nil {
				return "", fmt.Errorf("%s %q: %w", f.Kind(), f.Name, err)
			}
			b.WriteString(" DEFINER = " + definer)
		}
		if security == "" {
			security = old.Security
		}
		comment = old.Comment
	}
	b.WriteString(" " + strings.ToUpper(f.Kind()) + " " + qualified(f.SchemaName, f.Name) + "(")
	for i, a := range f.Args {
		if i > 0 {
			b.WriteString(", ")
		}
		switch a.Mode {
		case "":
			if f.Procedure {
				b.WriteString("IN ")
			}
		case "out", "inout":
			b.WriteString(strings.ToUpper(a.Mode) + " ")
		default:
			return "", fmt.Errorf("argument %q: mode %q is not supported on MySQL", a.Name, a.Mode)
		}
		b.WriteString(backtick(a.Name) + " " + a.Type)
	}
	b.WriteString(")")
	if !f.Procedure {
		b.WriteString(" RETURNS " + f.Returns)
	}
	if f.Deterministic {
		b.WriteString("\nDETERMINISTIC")
	}
	switch f.DataAccess {
	case "":
	case "no sql", "reads sql data", "modifies sql data":
		b.WriteString("\n" + strings.ToUpper(f.DataAccess))
	default:
		return "", fmt.Errorf("data_access %q is not valid", f.DataAccess)
	}
	switch strings.ToLower(security) {
	case "":
	case "definer", "invoker":
		b.WriteString("\nSQL SECURITY " + strings.ToUpper(security))
	default:
		return "", fmt.Errorf("security %q is not valid", security)
	}
	if comment != "" {
		b.WriteString("\nCOMMENT " + quoteString(comment))
	}
	b.WriteString("\n" + statementBody(f.Body))
	return b.String(), nil
}

// statementBody returns a routine's or trigger's body followed by the semicolon that
// ends the statement, on a line of its own when the body's last line has a comment
// that would swallow it.
func statementBody(body string) string {
	body = strings.TrimSpace(body)
	last := body[strings.LastIndex(body, "\n")+1:]
	if strings.Contains(last, "--") || strings.Contains(last, "#") || strings.Contains(last, "/*") {
		return body + "\n;"
	}
	return body + ";"
}

func dropRoutineStmt(f *schema.Function) string {
	return fmt.Sprintf("DROP %s IF EXISTS %s;", strings.ToUpper(f.Kind()), qualified(f.SchemaName, f.Name))
}
