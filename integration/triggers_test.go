//go:build integration

package integration

import (
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func pgTriggers(emailType, timing, viewQuery string) string {
	return `
function "normalize_email" {
  language = "plpgsql"
  returns  = "trigger"
  body     = <<-EOT
    BEGIN
      NEW.email := lower(NEW.email) || coalesce(TG_ARGV[0], '');
      RETURN NEW;
    END;
  EOT
}

function "count_deleted" {
  schema   = "audit"
  language = "plpgsql"
  returns  = "trigger"
  body     = "BEGIN INSERT INTO audit.deletions SELECT count(*) FROM gone; RETURN NULL; END"
}

function "insert_user" {
  language = "plpgsql"
  returns  = "trigger"
  body     = "BEGIN INSERT INTO users (email) VALUES (NEW.email); RETURN NEW; END"
}

table "deletions" {
  schema = "audit"
  column "n" {
    type = bigint
  }
}

table "users" {
  column "id" {
    type        = serial
    primary_key = true
  }
  column "email" {
    type = "` + emailType + `"
  }
  column "status" {
    type = "varchar(10)"
  }
  trigger "users_email" {
    timing   = "before"
    events   = ["insert", "update"]
    columns  = ["email"]
    for_each = "row"
    function = function.normalize_email
    args     = ["it's ${"\u0024"}$"]
  }
  trigger "users_status" {
    timing   = "` + timing + `"
    events   = ["update"]
    for_each = "row"
    when     = "OLD.status IS DISTINCT FROM NEW.status AND NEW.status <> 'x'"
    function = "normalize_email"
  }
  trigger "users_deleted" {
    timing    = "after"
    events    = ["delete"]
    for_each  = "statement"
    old_table = "gone"
    function  = "audit.count_deleted"
  }
}

view "user_emails" {
  as = "` + viewQuery + `"
  trigger "user_emails_insert" {
    timing   = "instead of"
    events   = ["insert"]
    for_each = "row"
    function = function.insert_user
  }
}
`
}

func TestPostgres_Triggers(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgTriggers("varchar(100)", "before", "SELECT id, email FROM users"))
	applyAndConverge(t, dir)
	pgExec(t, cfg, `INSERT INTO user_emails (email) VALUES ('A@B'); DELETE FROM users WHERE id > 100`)
	requireValue(t, cfg, "SELECT email FROM users", "a@bit's $$")
	requireValue(t, cfg, "SELECT n::text FROM audit.deletions", "0")
	_, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"audit", "public"})
	for _, want := range []string{`when = "old.status::text IS DISTINCT FROM new.status::text AND new.status::text <> 'x'::text"`,
		`function = "audit.count_deleted"`, `old_table = "gone"`, `timing = "instead of"`} {
		if !strings.Contains(out, want) {
			t.Errorf("inspect output is missing %q:\n%s", want, out)
		}
	}

	// A new timing is replaced in place; a new type of a column in UPDATE OF drops and
	// creates the trigger again around the change; a view created again gets its trigger.
	writeProject(t, dir, "postgres", cfg, pgTriggers("text", "after", "SELECT id, email, status FROM users"))
	result := plan(t, dir)
	requireOps(t, result, schema.OpReplaceTrigger, schema.OpDropTrigger, schema.OpCreateTrigger, schema.OpAlterColumn)
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))
	requireValue(t, cfg, "SELECT count(*)::text FROM pg_trigger WHERE tgname = 'user_emails_insert'", "1")

	// A trigger made by hand on a table of a schema whose triggers the files manage is
	// dropped; one of another schema stays, and keeps the function it uses.
	pgExec(t, cfg, `CREATE TRIGGER hand_made BEFORE INSERT ON users FOR EACH ROW EXECUTE FUNCTION normalize_email();
		CREATE SCHEMA other;
		CREATE TABLE other.t (id int);
		CREATE TRIGGER other_made BEFORE INSERT ON other.t FOR EACH ROW EXECUTE FUNCTION public.insert_user()`)
	result = plan(t, dir)
	if len(result.Operations) != 1 || result.Operations[0].Type != schema.OpDropTrigger || result.Operations[0].Trigger.Name != "hand_made" {
		t.Fatalf("ops:\n%s", describeOps(result.Operations))
	}
	apply(t, dir, result)
	writeProject(t, dir, "postgres", cfg, strings.ReplaceAll(pgTriggers("text", "after", "SELECT id, email, status FROM users"),
		"insert_user", "renamed"))
	if err := planError(t, dir); !strings.Contains(err.Error(), "trigger other_made on table other.t") {
		t.Errorf("err = %v", err)
	}
}

func mysqlTriggers(body string) string {
	return `
table "users" {
  column "id" {
    type        = serial
    primary_key = true
  }
  column "email" {
    type = "varchar(100)"
  }
  column "n" {
    type = integer
  }
  trigger "users_bi" {
    timing = "before"
    events = ["insert"]
    body   = "SET NEW.email = LOWER(NEW.email)"
  }
  trigger "users_bi_count" {
    timing = "before"
    events = ["insert"]
    body   = <<-EOT
      BEGIN
        -- it's "quoted" $$ $${x} %%{y} \n
        SET NEW.n = ` + body + `;
      END
    EOT
  }
  trigger "users_au" {
    timing = "after"
    events = ["update"]
    body   = "SET @changed = OLD.email <> NEW.email"
  }
}
`
}

func TestMySQL_Triggers(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, mysqlTriggers("1"))
	applyAndConverge(t, dir)
	_, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
	if i, j := strings.Index(out, `trigger "users_bi"`), strings.Index(out, `trigger "users_bi_count"`); i < 0 || j < i {
		t.Errorf("inspect writes the triggers of one timing and event in the order MySQL runs them:\n%s", out)
	}

	// Replacing a trigger keeps its definer, another account than cadabra's.
	owner, _ := mysqlUser(t, cfg, "owner")
	db := mysqlOpen(t, cfg)
	defer db.Close()
	for _, stmt := range []string{"DROP TRIGGER users_au",
		"CREATE DEFINER = '" + owner + "'@'%' TRIGGER users_au AFTER UPDATE ON users FOR EACH ROW SET @changed = OLD.email <> NEW.email",
		"CREATE TRIGGER hand_made BEFORE DELETE ON users FOR EACH ROW SET @x = 1"} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	writeProject(t, dir, "mysql", cfg, strings.Replace(mysqlTriggers("2"), "OLD.email <> NEW.email", "OLD.email <=> NEW.email", 1))
	result := plan(t, dir)
	requireOps(t, result, schema.OpReplaceTrigger, schema.OpDropTrigger)
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))
	var definer string
	if err := db.QueryRow(`SELECT DEFINER FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA = ? AND TRIGGER_NAME = 'users_au'`,
		cfg["name"]).Scan(&definer); err != nil || definer != owner+"@%" {
		t.Errorf("definer %s, %v", definer, err)
	}
	if _, err := db.Exec("INSERT INTO users (email) VALUES ('A@B')"); err != nil {
		t.Fatal(err)
	}
	var email string
	var n int
	if err := db.QueryRow("SELECT email, n FROM users").Scan(&email, &n); err != nil || email != "a@b" || n != 2 {
		t.Errorf("email %q, n %d, %v", email, n, err)
	}
}

// A view dropped and created again loses its triggers, so plan refuses to drop one with
// triggers the files don't declare.
func TestPostgres_ViewRebuildWithUndeclaredTriggers(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	files := func(query string) string {
		return `
table "items" {
  column "id" {
    type = integer
  }
  column "name" {
    type = text
  }
}

view "item_names" {
  as = "` + query + `"
}
`
	}
	writeProject(t, dir, "postgres", cfg, files("SELECT id, name FROM items"))
	applyAndConverge(t, dir)
	pgExec(t, cfg, `CREATE FUNCTION ins() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN RETURN NEW; END$$;
		CREATE TRIGGER hand_made INSTEAD OF INSERT ON item_names FOR EACH ROW EXECUTE FUNCTION ins()`)
	writeProject(t, dir, "postgres", cfg, files("SELECT name, id FROM items"))
	if err := planError(t, dir); !strings.Contains(err.Error(), `view "item_names" is dropped and created again, which drops its trigger "hand_made"`) {
		t.Errorf("err = %v", err)
	}
}

// A trigger on a partitioned table has a copy on each partition, which goes with it:
// replacing the trigger, or dropping it and its function, isn't refused because of
// the copies, and the copies are never read as triggers of the partition.
func TestPostgres_PartitionedTableTriggers(t *testing.T) {
	cfg := newPostgresDB(t)
	pgExec(t, cfg, `CREATE TABLE m (id integer, v varchar(10)) PARTITION BY RANGE (id);
		CREATE TABLE m1 PARTITION OF m FOR VALUES FROM (0) TO (100)`)
	files := func(vType, triggers string) string {
		return `
function "keep" {
  language = "plpgsql"
  returns  = "trigger"
  body     = "BEGIN RETURN NEW; END"
}

table "m" {
  column "id" {
    type = integer
  }
  column "v" {
    type = "` + vType + `"
  }
` + triggers + `
}

table "m1" {
  column "id" {
    type = integer
  }
  column "v" {
    type = "` + vType + `"
  }
}
`
	}
	both := `
  trigger "keep_m" {
    timing   = "before"
    events   = ["insert"]
    for_each = "row"
    function = "keep"
  }
  trigger "stamp_m" {
    timing   = "before"
    events   = ["update"]
    columns  = ["v"]
    for_each = "row"
    function = "stamp"
  }
`
	dir := t.TempDir()
	stamp := `
function "stamp" {
  language = "plpgsql"
  returns  = "trigger"
  body     = "BEGIN RETURN NEW; END"
}
`
	writeProject(t, dir, "postgres", cfg, files("varchar(10)", both)+stamp)
	applyAndConverge(t, dir)

	// Replaced in place, with its copy.
	writeProject(t, dir, "postgres", cfg, files("varchar(10)", strings.Replace(both, `"update"`, `"update", "delete"`, 1))+stamp)
	result := plan(t, dir)
	requireOps(t, result, schema.OpReplaceTrigger)
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))

	// Dropping the trigger and its function is not refused because of the copy on m1.
	writeProject(t, dir, "postgres", cfg, files("varchar(10)", both[:strings.Index(both, `  trigger "stamp_m"`)]))
	result = plan(t, dir)
	requireOps(t, result, schema.OpDropTrigger, schema.OpDropFunction)
	apply(t, dir, result)
	requireNoChanges(t, plan(t, dir))
}

// A trigger function whose name has a dot applies, plans no changes, and inspect writes
// it so that it reads back the same.
func TestPostgres_TriggerFunctionWithDot(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, `
function "stamp.v2" {
  language = "plpgsql"
  returns  = "trigger"
  body     = "BEGIN RETURN NEW; END"
}

table "t" {
  column "id" {
    type = integer
  }
  trigger "by_reference" {
    timing   = "before"
    events   = ["insert"]
    for_each = "row"
    function = function["stamp.v2"]
  }
  trigger "by_name" {
    timing   = "before"
    events   = ["update"]
    for_each = "row"
    function = "public.\"stamp.v2\""
  }
}
`)
	applyAndConverge(t, dir)
	inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
}
