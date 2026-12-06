//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

// Check expressions and index predicates are raw SQL that the database stores in its
// own form. Written in another, equivalent form, they must not be dropped and
// recreated on every plan.

const pgExpressionsHCL = `
table "payments" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "status" {
    type = "varchar(20)"
  }
  column "email" {
    type = text
  }
  column "amount" {
    type = "numeric(10,2)"
  }
  column "paid_at" {
    type = timestamptz
  }
  index "idx_payments_open" {
    columns = ["status"]
    where   = "status IN ('open','pending') AND amount>0"
  }
  index "idx_payments_example" {
    columns = ["email"]
    where   = "email LIKE '%@example.com'"
  }
  index "idx_payments_recent" {
    columns = ["paid_at"]
    where   = "paid_at >= '2024-01-01'"
  }
  check "status_known" {
    expr = "status IN ('open', 'pending', 'paid')"
  }
  check "status_not_void" {
    expr = "status != 'void'"
  }
  check "amount_range" {
    expr = "amount BETWEEN 0 AND 1000000"
  }
  check "amount_set" {
    expr = "COALESCE(amount, 0)>=0"
  }
  check "email_not_test" {
    expr = "email NOT LIKE 'test%'"
  }
  check "paid_recently" {
    expr = "paid_at >= '2020-01-01'::date"
  }
}
`

func TestPostgres_EquivalentExpressionsConverge(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgExpressionsHCL)
	applyAndConverge(t, dir)

	// A real change to an expression is still a change.
	changed := strings.NewReplacer(
		"status IN ('open','pending') AND amount>0", "status IN ('open') AND amount>0",
		"amount BETWEEN 0 AND 1000000", "amount BETWEEN 0 AND 500",
	).Replace(pgExpressionsHCL)
	writeProject(t, dir, "postgres", cfg, changed)
	result := applyAndConverge(t, dir)
	requireOps(t, result, schema.OpDropIndex, schema.OpAddIndex, schema.OpDropCheck, schema.OpAddCheck)
	if got := describeOps(result.Operations); strings.Count(got, "\n") != 4 {
		t.Errorf("expected only idx_payments_open and amount_range to change, got:\n%s", got)
	}
}

const mysqlExpressionsHCL = `
table "payments" {
  column "id" {
    type = integer
    primary_key = true
  }
  column "status" {
    type = "varchar(20)"
  }
  column "email" {
    type = text
  }
  column "amount" {
    type = "numeric(10,2)"
  }
  check "status_known" {
    expr = "status IN ('open', 'pending', 'paid')"
  }
  check "status_not_void" {
    expr = "status != 'void'"
  }
  check "amount_range" {
    expr = "amount BETWEEN 0 AND 1000000"
  }
  check "amount_set" {
    expr = "COALESCE(amount, 0)>=0"
  }
  check "email_not_test" {
    expr = "email NOT LIKE 'test%'"
  }
}
`

func TestMySQL_EquivalentExpressionsConverge(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, mysqlExpressionsHCL)
	applyAndConverge(t, dir)

	// A real change to an expression is still a change.
	writeProject(t, dir, "mysql", cfg, strings.Replace(mysqlExpressionsHCL, "BETWEEN 0 AND 1000000", "BETWEEN 0 AND 500", 1))
	result := applyAndConverge(t, dir)
	if got := describeOps(result.Operations); strings.Count(got, "\n") != 2 || !strings.Contains(got, "amount_range") {
		t.Errorf("expected only amount_range to change, got:\n%s", got)
	}
}
