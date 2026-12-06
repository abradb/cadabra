package planner

import (
	"errors"
	"fmt"
	"strings"

	"github.com/abradb/cadabra/provider"
)

// ApplyError reports a failed apply: the statement that failed and, when the database
// can't roll back schema changes, which statements before it stayed applied.
type ApplyError struct {
	Statements    []string // every statement of the plan, in order
	Failed        int      // index of the statement that failed; -1 when unknown
	Transactional bool     // the statements ran in one transaction, which was rolled back
	StateFile     string   // the state file in use, which a partial apply leaves out of date
	Err           error
}

func newApplyError(statements []string, transactional bool, err error) *ApplyError {
	ae := &ApplyError{Statements: statements, Failed: -1, Transactional: transactional, Err: err}
	var execErr *provider.ExecError
	if errors.As(err, &execErr) && execErr.Index >= 0 && execErr.Index < len(statements) {
		ae.Failed = execErr.Index
		ae.Err = execErr.Err
	}
	return ae
}

// Applied returns the statements that ran before the failure and stay applied. It is
// empty when the statements ran in a transaction.
func (e *ApplyError) Applied() []string {
	if e.Transactional || e.Failed < 0 {
		return nil
	}
	return e.Statements[:e.Failed]
}

// NotApplied returns the failed statement and those after it, which did not run.
func (e *ApplyError) NotApplied() []string {
	if e.Transactional || e.Failed < 0 {
		return e.Statements
	}
	return e.Statements[e.Failed:]
}

func (e *ApplyError) Unwrap() error {
	return e.Err
}

func (e *ApplyError) Error() string {
	var b strings.Builder
	if e.Failed < 0 {
		fmt.Fprintf(&b, "%v", e.Err)
	} else {
		fmt.Fprintf(&b, "statement %d of %d failed: %v\n\n  %s\n",
			e.Failed+1, len(e.Statements), e.Err, indent(e.Statements[e.Failed]))
	}

	switch {
	case e.Transactional:
		b.WriteString("\nThe changes were rolled back, so the database is unchanged.")
	case e.Failed < 0:
		b.WriteString("\nIt is not known which statements ran. Run `cadabra plan` to see what is left to do.")
	default:
		applied, notApplied := e.Applied(), e.NotApplied()
		b.WriteString("\nThe database can't roll back schema changes, so the statements before the failed one stay applied.\n")
		fmt.Fprintf(&b, "\nApplied (%d of %d):\n", len(applied), len(e.Statements))
		if len(applied) == 0 {
			b.WriteString("  (none)\n")
		}
		for _, stmt := range applied {
			fmt.Fprintf(&b, "  %s\n", indent(stmt))
		}
		fmt.Fprintf(&b, "\nNot applied (%d, starting with the failed statement):\n", len(notApplied))
		for _, stmt := range notApplied {
			fmt.Fprintf(&b, "  %s\n", indent(stmt))
		}
		if e.StateFile != "" && len(applied) > 0 {
			fmt.Fprintf(&b, "\nThe state file %s was not updated, so it no longer matches the database. "+
				"Plan against the database, without --state-file, to see where it stands.\n", e.StateFile)
		}
		b.WriteString("\nFix the cause, then run `cadabra plan` to see the changes that are left and `cadabra apply` to make them.")
	}
	return b.String()
}

// indent indents the continuation lines of a multi-line statement to line up with
// its first line.
func indent(stmt string) string {
	return strings.ReplaceAll(stmt, "\n", "\n  ")
}
