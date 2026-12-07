//go:build integration

package integration

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"

	"github.com/abradb/cadabra/planner"
)

// lockFindings returns the names of the columns, checks and foreign keys the plan's
// lint reports a rewrite, copy or write-blocking lock for.
func lockFindings(p *planner.Plan) []string {
	objectRe := regexp.MustCompile(`^(?:column|check|foreign key) "([^"]+)"`)
	seen := map[string]bool{}
	for _, f := range p.Lint {
		switch f.Rule {
		case "lock/column-type-change", "lock/add-column-rewrite", "lock/add-check", "lock/add-foreign-key":
			if m := objectRe.FindStringSubmatch(f.Object); m != nil {
				seen[m[1]] = true
			}
		}
	}
	return sortedKeys(seen)
}

func sortedKeys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func lintRules(p *planner.Plan) map[string]bool {
	out := map[string]bool{}
	for _, f := range p.Lint {
		out[f.Rule] = true
	}
	return out
}

const pgLintBase = `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" { type = "varchar(50)" }
  column "age" { type = integer }
  column "nick" { type = "varchar(20)" }
  column "price" { type = "numeric(10,2)" }
  column "seen" { type = "timestamp(3)" }
  column "code" { type = text }
}
`

const pgLintChanged = `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" { type = "varchar(100)" }
  column "age" { type = bigint }
  column "nick" { type = "varchar(10)" }
  column "price" { type = "numeric(12,2)" }
  column "seen" { type = "timestamp(6)" }
  column "code" { type = "varchar(10)" }
  column "token" {
    type = uuid
    default = "gen_random_uuid()"
  }
  column "created" {
    type = timestamptz
    default = "now()"
  }
  column "flag" {
    type = boolean
    not_null = true
    default = "false"
  }
  column "seq" { type = bigserial }
  column "ident" {
    type = bigint
    generated = "by_default"
  }
  column "total" {
    type = bigint
    computed = "id * 2"
    stored = true
  }
}
`

// lint reports a column change or new column as rewriting the table exactly when
// PostgreSQL rewrites it (gives it a new relfilenode), for the server version under test.
func TestPostgres_Lint_RewritesMatchServer(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgLintBase)
	apply(t, dir, plan(t, dir))

	ctx := context.Background()
	conn := pgConnect(t, cfg)
	defer conn.Close(ctx)
	if _, err := conn.Exec(ctx, `INSERT INTO users VALUES (1, 'a@b.c', 30, 'ab', 9.5, now(), 'xy')`); err != nil {
		t.Fatal(err)
	}

	writeProject(t, dir, "postgres", cfg, pgLintChanged)
	change := plan(t, dir)

	// Run the statements one at a time, noting which rewrite the table.
	columnRe := regexp.MustCompile(`(?:ALTER COLUMN|ADD COLUMN) "([^"]+)"`)
	rewritten := map[string]bool{}
	relfile := func() uint32 {
		var n uint32
		if err := conn.QueryRow(ctx, `SELECT relfilenode FROM pg_class WHERE oid = 'public.users'::regclass`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, stmt := range change.SQL {
		before := relfile()
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
		if m := columnRe.FindStringSubmatch(stmt); m != nil && relfile() != before {
			rewritten[m[1]] = true
		}
	}
	got, want := strings.Join(lockFindings(change), ","), strings.Join(sortedKeys(rewritten), ",")
	if got != want {
		t.Errorf("lint reports rewrites for %q, PostgreSQL rewrote the table for %q\nSQL:\n%s", got, want,
			strings.Join(change.SQL, "\n"))
	}
	if expected := "age,code,ident,nick,seq,token,total"; got != expected {
		t.Errorf("lint reports rewrites for %q, want %q", got, expected)
	}
	requireNoChanges(t, plan(t, dir))
}

// The fixes lint suggests on PostgreSQL work: an index created concurrently, and a check
// and a foreign key added NOT VALID and validated by hand, are found by the next plan,
// which plans nothing for them, and a validated check that the column IS NOT NULL
// makes SET NOT NULL a change lint doesn't report.
func TestPostgres_Lint_SuggestedFixesConverge(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	base := `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" { type = text }
  column "age" { type = integer }
}
table "posts" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "user_id" { type = bigint }
}
`
	writeProject(t, dir, "postgres", cfg, base)
	apply(t, dir, plan(t, dir))

	changed := `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" {
    type = text
    not_null = true
  }
  column "age" { type = integer }
  check "age_positive" { expr = "age > 0" }
  check "email_not_null" { expr = "email IS NOT NULL" }
}
table "posts" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "user_id" { type = bigint }
  index "idx_posts_user" { columns = ["user_id"] }
  foreign_key "fk_posts_user" {
    columns = ["user_id"]
    references = "users"
    ref_columns = ["id"]
  }
}
`
	writeProject(t, dir, "postgres", cfg, changed)
	before := lintRules(plan(t, dir))
	for _, rule := range []string{"lock/index-not-concurrent", "lock/add-check", "lock/add-foreign-key"} {
		if !before[rule] {
			t.Errorf("lint should report %s before the fixes; got %v", rule, sortedKeys(before))
		}
	}

	// The fixes, as the findings suggest them, outside a transaction.
	ctx := context.Background()
	conn := pgConnect(t, cfg)
	defer conn.Close(ctx)
	for _, stmt := range []string{
		`INSERT INTO users VALUES (1, 'a@b.c', 30)`,
		`INSERT INTO posts VALUES (1, 1)`,
		`CREATE INDEX CONCURRENTLY "idx_posts_user" ON "public"."posts" ("user_id")`,
		`ALTER TABLE "public"."users" ADD CONSTRAINT "age_positive" CHECK (age > 0) NOT VALID`,
		`ALTER TABLE "public"."users" VALIDATE CONSTRAINT "age_positive"`,
		`ALTER TABLE "public"."posts" ADD CONSTRAINT "fk_posts_user" FOREIGN KEY ("user_id") REFERENCES "public"."users" ("id") NOT VALID`,
		`ALTER TABLE "public"."posts" VALIDATE CONSTRAINT "fk_posts_user"`,
		`ALTER TABLE "public"."users" ADD CONSTRAINT "email_not_null" CHECK ("email" IS NOT NULL) NOT VALID`,
		`ALTER TABLE "public"."users" VALIDATE CONSTRAINT "email_not_null"`,
	} {
		if _, err := conn.Exec(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	after := plan(t, dir)
	if len(after.Operations) != 1 || len(after.Lint) != 0 {
		t.Errorf("after the fixes, want only SET NOT NULL without findings; got:\n%s\nlint: %+v",
			describeOps(after.Operations), after.Lint)
	}
	apply(t, dir, after)
	requireNoChanges(t, plan(t, dir))
}

// Plans without changes, or that only create tables, have no lock findings, and a
// lint_ignore block moves a finding to the suppressed ones.
func TestPostgres_Lint_NewTablesAndSuppressions(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgLintBase)
	first := plan(t, dir)
	if len(first.Lint) != 0 {
		t.Errorf("creating tables has findings: %+v", first.Lint)
	}
	apply(t, dir, first)
	if again := plan(t, dir); len(again.Lint) != 0 || len(again.LintSuppressed) != 0 {
		t.Errorf("a plan without changes has findings: %+v", again.Lint)
	}

	writeProject(t, dir, "postgres", cfg, strings.Replace(pgLintBase, `column "age" { type = integer }`, `column "age" {
    type = bigint
    lint_ignore "lock/column-type-change" {
      reason = "users is small"
    }
  }`, 1))
	change := plan(t, dir)
	if len(change.Lint) != 0 || len(change.LintSuppressed) != 1 || change.LintSuppressed[0].Reason != "users is small" {
		t.Errorf("findings %+v, suppressed %+v", change.Lint, change.LintSuppressed)
	}
	apply(t, dir, change)
	requireNoChanges(t, plan(t, dir))
}

const mysqlLintBase = `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" { type = "varchar(50)" }
  column "name" { type = "varchar(50)" }
  column "latin" {
    type = "varchar(100)"
    charset = "latin1"
  }
  column "age" { type = integer }
  column "status" { type = native("enum('a','b')") }
  column "kind" { type = native("enum('a','b')") }
}
table "posts" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "user_id" { type = bigint }
}
`

const mysqlLintChanged = `
table "users" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "email" { type = "varchar(60)" }
  column "name" { type = "varchar(100)" }
  column "latin" {
    type = "varchar(255)"
    charset = "latin1"
  }
  column "age" {
    type = integer
    not_null = true
  }
  column "status" { type = native("enum('a','b','c')") }
  column "kind" { type = native("enum('b','a')") }
  column "total" {
    type = integer
    computed = "age * 2"
    stored = true
  }
  column "virt" {
    type = integer
    computed = "age * 3"
  }
  column "level" {
    type = integer
    not_null = true
  }
  column "big" { type = bigint }
  check "age_positive" { expr = "age > 0" }
}
table "posts" {
  column "id" {
    type = bigint
    primary_key = true
  }
  column "user_id" { type = bigint }
  index "idx_posts_user" { columns = ["user_id"] }
  foreign_key "fk_posts_user" {
    columns = ["user_id"]
    references = "users"
    ref_columns = ["id"]
  }
}
`

// lint reports a MySQL change as copying the table or blocking writes exactly when the
// server refuses to make it with ALGORITHM=INPLACE, LOCK=NONE, for the version under test.
func TestMySQL_Lint_AlgorithmsMatchServer(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, mysqlLintBase)
	apply(t, dir, plan(t, dir))

	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec("INSERT INTO users VALUES (1, 'a@b.c', 'n', 'l', 30, 'a', 'b'), (2, 'd@e.f', 'm', 'k', 40, 'b', 'a')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO posts VALUES (1, 1)"); err != nil {
		t.Fatal(err)
	}

	writeProject(t, dir, "mysql", cfg, mysqlLintChanged)
	change := plan(t, dir)

	objectRe := regexp.MustCompile("(?:MODIFY COLUMN|ADD COLUMN|ADD CONSTRAINT) `([^`]+)`")
	blocked := map[string]bool{}
	for _, stmt := range change.SQL {
		m := objectRe.FindStringSubmatch(stmt)
		if m == nil || !strings.HasPrefix(stmt, "ALTER TABLE") {
			if _, err := db.Exec(stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
			continue
		}
		_, err := db.Exec(strings.TrimSuffix(stmt, ";") + ", ALGORITHM=INPLACE, LOCK=NONE")
		var me *mysql.MySQLError
		switch {
		case err == nil:
		case errors.As(err, &me) && (me.Number == 1845 || me.Number == 1846):
			blocked[m[1]] = true
			if _, err := db.Exec(stmt); err != nil {
				t.Fatalf("%s: %v", stmt, err)
			}
		default:
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	got, want := strings.Join(lockFindings(change), ","), strings.Join(sortedKeys(blocked), ",")
	if got != want {
		t.Errorf("lint reports copies or locks for %q, MySQL refused ALGORITHM=INPLACE, LOCK=NONE for %q\nSQL:\n%s", got, want,
			strings.Join(change.SQL, "\n"))
	}
	if expected := "age_positive,fk_posts_user,kind,name,total"; got != expected {
		t.Errorf("lint reports copies or locks for %q, want %q", got, expected)
	}
	if r := lintRules(change); !r["safety/not-null-without-default"] || r["lock/index-not-concurrent"] {
		t.Errorf("rules: %v", sortedKeys(r))
	}
	requireNoChanges(t, plan(t, dir))
}
