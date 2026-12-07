//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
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
  column "ts_p" { type = "timestamp(3)" }
  column "ts_n" { type = timestamp }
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
  column "ts_p" { type = "timestamptz(3)" }
  column "ts_n" { type = timestamp }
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
	if _, err := conn.Exec(ctx, `INSERT INTO users VALUES (1, 'a@b.c', 30, 'ab', 9.5, now(), 'xy', now(), now())`); err != nil {
		t.Fatal(err)
	}
	conn.Close(ctx)

	// The test server's TimeZone is UTC, where timestamp(3) to timestamptz(3) still
	// rewrites the table.
	writeProject(t, dir, "postgres", cfg, pgLintChanged)
	got := requireRewritesMatch(t, cfg, plan(t, dir))
	if expected := "age,code,ident,nick,seq,token,total,ts_p"; got != expected {
		t.Errorf("lint reports rewrites for %q, want %q", got, expected)
	}
	requireNoChanges(t, plan(t, dir))

	// Without a precision, timestamp to timestamptz rewrites the table when the TimeZone
	// isn't UTC.
	admin := pgConnect(t, cfg)
	if _, err := admin.Exec(ctx, fmt.Sprintf(`ALTER DATABASE %q SET TimeZone = 'America/New_York'`, cfg["name"])); err != nil {
		t.Fatal(err)
	}
	admin.Close(ctx)
	writeProject(t, dir, "postgres", cfg, strings.Replace(pgLintChanged, `column "ts_n" { type = timestamp }`,
		`column "ts_n" { type = timestamptz }`, 1))
	change := plan(t, dir)
	if got := requireRewritesMatch(t, cfg, change); got != "ts_n" {
		t.Errorf("lint reports rewrites for %q, want ts_n", got)
	}
	for _, f := range change.Lint {
		if f.Rule == "lock/column-type-change" && !strings.Contains(f.Message, "unless the TimeZone of the session") {
			t.Errorf("the finding should say when the change doesn't rewrite the table: %s", f.Message)
		}
	}
	requireNoChanges(t, plan(t, dir))
}

// requireRewritesMatch runs a plan's statements one at a time on a new connection,
// noting which rewrite the users table, and requires lint to report a rewrite for
// exactly those columns. It returns them.
func requireRewritesMatch(t *testing.T, cfg map[string]string, change *planner.Plan) string {
	t.Helper()
	ctx := context.Background()
	conn := pgConnect(t, cfg)
	defer conn.Close(ctx)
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
	return got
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
  column "virt" {
    type = bigint
    computed = "id * 3"
  }
  column "stot" {
    type = bigint
    computed = "id * 2"
    stored = true
  }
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
    type = bigint
    computed = "id * 4"
  }
  column "stot" {
    type = bigint
    computed = "id * 5"
    stored = true
  }
  column "virt2" {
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
	if _, err := db.Exec("INSERT INTO users (id, email, name, latin, age, status, kind) VALUES " +
		"(1, 'a@b.c', 'n', 'l', 30, 'a', 'b'), (2, 'd@e.f', 'm', 'k', 40, 'b', 'a')"); err != nil {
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
	if expected := "age_positive,fk_posts_user,kind,name,stot,total,virt"; got != expected {
		t.Errorf("lint reports copies or locks for %q, want %q", got, expected)
	}
	if r := lintRules(change); !r["safety/not-null-without-default"] || r["lock/index-not-concurrent"] {
		t.Errorf("rules: %v", sortedKeys(r))
	}
	requireNoChanges(t, plan(t, dir))
}

// lint reports a MySQL primary key drop exactly when the server refuses it with
// ALGORITHM=INPLACE, LOCK=NONE: when no other key replaces it in the same statement.
func TestMySQL_Lint_DropPrimaryKeyMatchesServer(t *testing.T) {
	keyed := func(on string) string {
		key := func(col string) string {
			if col == on {
				return "    primary_key = true\n"
			}
			return ""
		}
		return `
table "t" {
  column "id" {
    type = bigint
    not_null = true
` + key("id") + `  }
  column "code" {
    type = bigint
    not_null = true
` + key("code") + `  }
}
`
	}
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, keyed("id"))
	apply(t, dir, plan(t, dir))
	db := mysqlOpen(t, cfg)
	defer db.Close()
	if _, err := db.Exec("INSERT INTO t VALUES (1, 10), (2, 20)"); err != nil {
		t.Fatal(err)
	}

	for _, next := range []string{"code", ""} {
		writeProject(t, dir, "mysql", cfg, keyed(next))
		change := plan(t, dir)
		reported := false
		for _, f := range change.Lint {
			reported = reported || f.Rule == "lock/drop-primary-key"
		}
		refused := false
		for _, stmt := range change.SQL {
			_, err := db.Exec(strings.TrimSuffix(stmt, ";") + ", ALGORITHM=INPLACE, LOCK=NONE")
			var me *mysql.MySQLError
			switch {
			case err == nil:
			case errors.As(err, &me) && (me.Number == 1845 || me.Number == 1846):
				refused = true
				if _, err := db.Exec(stmt); err != nil {
					t.Fatalf("%s: %v", stmt, err)
				}
			default:
				t.Fatalf("%s: %v", stmt, err)
			}
		}
		if reported != refused || reported != (next == "") {
			t.Errorf("primary key on %q: lint reported %v, MySQL refused INPLACE %v\nSQL:\n%s", next, reported, refused,
				strings.Join(change.SQL, "\n"))
		}
		requireNoChanges(t, plan(t, dir))
	}
}
