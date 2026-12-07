package planner

import (
	"fmt"
	"io"
)

// ApplyWarnings returns what a user should know before applying plan.
func ApplyWarnings(plan *Plan) []string {
	var out []string
	if n := len(plan.Destructive); n > 0 {
		out = append(out, fmt.Sprintf("this plan deletes data or can lose it (%d %s listed above). "+
			"cadabra can't undo this after it is applied.", n, plural(n, "change", "changes")))
	}
	if n := len(plan.PrivilegeChanges); n > 0 {
		out = append(out, fmt.Sprintf("this plan changes whose privileges views or routines use (%d %s listed above).",
			n, plural(n, "change", "changes")))
	}
	if !plan.Transactional && len(plan.SQL) > 1 {
		out = append(out, fmt.Sprintf("%s can't roll back schema changes. cadabra runs these %d statements one at a time, "+
			"and if one fails, the statements before it stay applied. cadabra then lists which statements ran "+
			"and which didn't. Back up the database first if it holds data you can't lose.",
			databaseName(plan), len(plan.SQL)))
	}
	return out
}

// FormatApplyWarnings writes ApplyWarnings to w.
func FormatApplyWarnings(plan *Plan, w io.Writer) {
	for _, warning := range ApplyWarnings(plan) {
		yellow.Fprintf(w, "\nWarning: %s\n", warning)
	}
}

func databaseName(plan *Plan) string {
	if plan.Desired == nil {
		return "The database"
	}
	switch plan.Desired.Database.Type {
	case "mysql":
		return "MySQL"
	case "postgres":
		return "PostgreSQL"
	}
	return "The database"
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
