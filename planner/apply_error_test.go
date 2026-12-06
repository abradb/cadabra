package planner

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

var applyStatements = []string{
	"ALTER TABLE `t` ADD COLUMN `a` INT;",
	"CREATE UNIQUE INDEX `u` ON `t` (`b`);",
	"ALTER TABLE `t` DROP COLUMN `c`;",
}

func TestApplyError_NonTransactionalListsAppliedStatements(t *testing.T) {
	cause := errors.New("Duplicate entry 'x' for key 'u'")
	err := newApplyError(applyStatements, false, fmt.Errorf("wrapped: %w",
		&provider.ExecError{Index: 1, Statement: applyStatements[1], Err: cause, Committed: 1}))

	if got := err.Applied(); len(got) != 1 || got[0] != applyStatements[0] {
		t.Errorf("Applied = %q", got)
	}
	if got := err.NotApplied(); len(got) != 2 || got[0] != applyStatements[1] {
		t.Errorf("NotApplied = %q", got)
	}
	if !errors.Is(err, cause) {
		t.Error("ApplyError should unwrap to the database error")
	}

	msg := err.Error()
	for _, want := range []string{
		"statement 2 of 3 failed: Duplicate entry",
		"Applied (1 of 3):\n  ALTER TABLE `t` ADD COLUMN `a` INT;",
		"Not applied (2):\n  CREATE UNIQUE INDEX",
		"stay applied",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "state file") {
		t.Errorf("no state file is in use:\n%s", msg)
	}

	err.StateFile = ".dbstate/state.json"
	if !strings.Contains(err.Error(), "state file .dbstate/state.json was not updated") {
		t.Errorf("message should say the state file is out of date:\n%s", err.Error())
	}
}

func TestApplyError_FirstStatementFails(t *testing.T) {
	err := newApplyError(applyStatements, false, &provider.ExecError{Index: 0, Statement: applyStatements[0], Err: errors.New("boom")})
	if len(err.Applied()) != 0 {
		t.Errorf("Applied = %q", err.Applied())
	}
	if !strings.Contains(err.Error(), "Applied (0 of 3):\n  (none)") {
		t.Errorf("message:\n%s", err.Error())
	}
}

func TestApplyError_TransactionalSaysRolledBack(t *testing.T) {
	err := newApplyError(applyStatements, true, &provider.ExecError{Index: 2, Statement: applyStatements[2], Err: errors.New("boom")})
	if len(err.Applied()) != 0 || len(err.NotApplied()) != 3 {
		t.Errorf("a rolled back transaction applies nothing: applied %q", err.Applied())
	}
	msg := err.Error()
	if !strings.Contains(msg, "statement 3 of 3 failed: boom") || !strings.Contains(msg, "rolled back, so the database is unchanged") {
		t.Errorf("message:\n%s", msg)
	}
	if strings.Contains(msg, "Applied (") {
		t.Errorf("nothing stays applied after a rollback:\n%s", msg)
	}
}

func TestApplyError_UnknownStatement(t *testing.T) {
	err := newApplyError(applyStatements, false, errors.New("connection reset"))
	if err.Failed != -1 || !strings.Contains(err.Error(), "not known which statements ran") {
		t.Errorf("message:\n%s", err.Error())
	}
}

func TestApplyWarnings_NonTransactional(t *testing.T) {
	plan := &Plan{
		SQL:     applyStatements,
		Desired: &schema.Schema{Database: schema.DatabaseConfig{Type: "mysql"}},
	}
	warnings := ApplyWarnings(plan)
	if len(warnings) != 1 || !strings.Contains(warnings[0], "MySQL can't roll back schema changes") ||
		!strings.Contains(warnings[0], "3 statements one at a time") {
		t.Errorf("warnings = %q", warnings)
	}

	plan.Transactional = true
	if w := ApplyWarnings(plan); len(w) != 0 {
		t.Errorf("transactional plan warnings = %q", w)
	}
	// A single statement either runs or doesn't.
	plan.Transactional, plan.SQL = false, applyStatements[:1]
	if w := ApplyWarnings(plan); len(w) != 0 {
		t.Errorf("single statement warnings = %q", w)
	}
}

// Enum values committed in a transaction of their own stay added when the rest fails.
func TestApplyError_TransactionalWithCommittedEnumValues(t *testing.T) {
	stmts := []string{`ALTER TYPE "s" ADD VALUE 'c';`, `ALTER TABLE "t" ALTER COLUMN "s" SET DEFAULT 'c';`, `DROP TABLE "x";`}
	err := newApplyError(stmts, true, &provider.ExecError{Index: 2, Statement: stmts[2], Err: errors.New("boom"), Committed: 1})
	if len(err.Applied()) != 1 || len(err.NotApplied()) != 2 {
		t.Errorf("applied %q, not applied %q", err.Applied(), err.NotApplied())
	}
	msg := err.Error()
	for _, want := range []string{"enum values were added first", "Applied (1 of 3):\n  ALTER TYPE", "Not applied (2):"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}
}

// A statement interrupted by a lost connection may have run on the server.
func TestApplyError_ConnectionLostMayHaveApplied(t *testing.T) {
	err := newApplyError(applyStatements, false, &provider.ExecError{Index: 1, Statement: applyStatements[1],
		Err: errors.New("invalid connection"), Committed: 1, MaybeApplied: true})
	msg := err.Error()
	for _, want := range []string{"the server may have run it too", "Run `cadabra plan` to see the current state",
		"Not applied (2, though the first may have run):"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message lacks %q:\n%s", want, msg)
		}
	}

	// In a transaction that was rolled back, nothing ran.
	err = newApplyError(applyStatements, true, &provider.ExecError{Index: 1, Statement: applyStatements[1],
		Err: errors.New("conn closed"), MaybeApplied: true})
	if strings.Contains(err.Error(), "may have run") {
		t.Errorf("a rolled back transaction can't have run the statement:\n%s", err.Error())
	}
}
