package planner

import (
	"errors"
	"fmt"
	"strings"

	"github.com/abradb/cadabra/provider"
)

// ApplyError reports a failed apply: the statement that failed and which statements
// stayed applied, because the database can't roll back schema changes or because they
// were committed in an earlier transaction.
type ApplyError struct {
	Statements    []string // every statement of the plan, in order
	Failed        int      // index of the statement that failed; -1 when unknown
	Committed     int      // how many statements, from the start, stay applied
	MaybeApplied  bool     // the connection was lost while the failed statement ran
	Transactional bool     // the statements ran in a transaction, which was rolled back
	StateFile     string   // the state file in use, which a partial apply leaves out of date
	Err           error
}

func newApplyError(statements []string, transactional bool, err error) *ApplyError {
	ae := &ApplyError{Statements: statements, Failed: -1, Transactional: transactional, Err: err}
	var execErr *provider.ExecError
	if errors.As(err, &execErr) {
		if execErr.Index >= 0 && execErr.Index < len(statements) {
			ae.Failed = execErr.Index
		}
		if execErr.Committed > 0 && execErr.Committed <= len(statements) {
			ae.Committed = execErr.Committed
		}
		ae.MaybeApplied = execErr.MaybeApplied && !transactional
		ae.Err = execErr.Err
	}
	return ae
}

// known reports whether it is known which statements stay applied.
func (e *ApplyError) known() bool {
	return e.Transactional || e.Failed >= 0
}

// Applied returns the statements that stay applied.
func (e *ApplyError) Applied() []string {
	return e.Statements[:e.Committed]
}

// NotApplied returns the statements that did not run or were rolled back, starting
// with the failed one.
func (e *ApplyError) NotApplied() []string {
	return e.Statements[e.Committed:]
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
	case e.Transactional && e.Committed == 0:
		b.WriteString("\nThe changes were rolled back, so the database is unchanged.")
		return b.String()
	case !e.known():
		b.WriteString("\nIt is not known which statements ran. Run `cadabra plan` to see what is left to do.")
		return b.String()
	case e.Transactional:
		b.WriteString("\nPostgreSQL can't use a new enum value in the transaction that adds it, so the enum values " +
			"were added first, in a transaction of their own. They stay added; the other statements were rolled back.\n")
	default:
		b.WriteString("\nThe database can't roll back schema changes, so the statements before the failed one stay applied.\n")
		if e.MaybeApplied {
			b.WriteString("The connection was lost while the failed statement ran, so the server may have run it too. " +
				"Run `cadabra plan` to see the current state before applying again.\n")
		}
	}

	applied, notApplied := e.Applied(), e.NotApplied()
	fmt.Fprintf(&b, "\nApplied (%d of %d):\n", len(applied), len(e.Statements))
	if len(applied) == 0 {
		b.WriteString("  (none)\n")
	}
	for _, stmt := range applied {
		fmt.Fprintf(&b, "  %s\n", indent(stmt))
	}
	if e.MaybeApplied {
		fmt.Fprintf(&b, "\nNot applied (%d, though the first may have run):\n", len(notApplied))
	} else {
		fmt.Fprintf(&b, "\nNot applied (%d):\n", len(notApplied))
	}
	for _, stmt := range notApplied {
		fmt.Fprintf(&b, "  %s\n", indent(stmt))
	}
	if e.StateFile != "" && len(applied) > 0 {
		fmt.Fprintf(&b, "\nThe state file %s was not updated, so it no longer matches the database. "+
			"Plan against the database, without --state-file, to see where it stands.\n", e.StateFile)
	}
	b.WriteString("\nFix the cause, then run `cadabra plan` to see the changes that are left and `cadabra apply` to make them.")
	return b.String()
}

// indent indents the continuation lines of a multi-line statement to line up with
// its first line.
func indent(stmt string) string {
	return strings.ReplaceAll(stmt, "\n", "\n  ")
}
