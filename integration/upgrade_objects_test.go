//go:build integration

package integration

import (
	"testing"
)

// Schema files written for 0.6, which managed tables and enums only, declare no views,
// materialized views, sequences or extensions, and those written for 0.7 no functions,
// procedures or triggers. Against a database that has them, made by hand or by other
// tools, they plan no changes: cadabra manages a kind of object only where the files
// declare one.

const upgradeTables = `
enum "status" {
  values = ["a", "b"]
}

table "users" {
  column "id" {
    type        = serial
    primary_key = true
  }
  column "email" {
    type = native("citext")
  }
  column "status" {
    type = "enum.status"
  }
}

table "invoices" {
  column "id" {
    type        = bigserial
    primary_key = true
  }
  column "number" {
    type     = serial
    not_null = true
  }
}
`

func TestPostgres_UpgradeLeavesUnmanagedObjects(t *testing.T) {
	cfg := newPostgresDB(t)
	pgExec(t, cfg, `CREATE EXTENSION citext; CREATE EXTENSION pgcrypto`)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, upgradeTables)
	applyAndConverge(t, dir)

	// 0.6 read any integer column with a nextval default as serial, and inspect wrote
	// it so: invoices.number reads from a sequence it doesn't own.
	pgExec(t, cfg, `CREATE SEQUENCE invoice_numbers START 1000;
		ALTER TABLE invoices ALTER COLUMN number SET DEFAULT nextval('invoice_numbers');
		DROP SEQUENCE invoices_number_seq`)
	pgExec(t, cfg, `CREATE SEQUENCE standalone;
		CREATE VIEW user_emails AS SELECT id, email FROM users;
		CREATE VIEW recent AS SELECT * FROM user_emails WHERE id > 10;
		CREATE MATERIALIZED VIEW user_counts AS SELECT status, count(*) FROM users GROUP BY status;
		CREATE INDEX user_counts_status ON user_counts (status);
		CREATE SCHEMA reports;
		CREATE VIEW reports.all_users AS SELECT * FROM users`)
	// Functions, overloads, a procedure, a trigger function and a trigger, and an
	// SQL-standard body, as 0.7 users have them.
	pgExec(t, cfg, `CREATE FUNCTION add(a integer, b integer) RETURNS integer LANGUAGE sql AS 'SELECT a + b';
		CREATE FUNCTION add(a text, b text) RETURNS text LANGUAGE sql AS 'SELECT a || b';
		CREATE FUNCTION answer() RETURNS integer LANGUAGE sql IMMUTABLE RETURN 42;
		CREATE PROCEDURE reset_users() LANGUAGE sql AS 'DELETE FROM users';
		CREATE FUNCTION touch() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN NEW.email := lower(NEW.email); RETURN NEW; END$$;
		CREATE TRIGGER users_touch BEFORE INSERT OR UPDATE OF email ON users FOR EACH ROW
		  WHEN (NEW.email IS NOT NULL) EXECUTE FUNCTION touch();
		CREATE FUNCTION reports.total() RETURNS bigint LANGUAGE sql AS 'SELECT count(*) FROM public.users'`)

	requireNoChanges(t, plan(t, dir))

	// The same with the file inspect writes now, which declares them all.
	inspectDir := t.TempDir()
	inspectInto(t, "postgres", cfg, []string{"public"}, inspectDir)
	requireNoChanges(t, plan(t, inspectDir))
}

func TestMySQL_UpgradeLeavesUnmanagedObjects(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, `
table "users" {
  column "id" {
    type        = serial
    primary_key = true
  }
  column "email" {
    type = "varchar(100)"
  }
}
`)
	applyAndConverge(t, dir)
	db := mysqlOpen(t, cfg)
	defer db.Close()
	for _, stmt := range []string{
		"CREATE VIEW user_emails AS SELECT id, email FROM users",
		"CREATE VIEW recent AS SELECT * FROM user_emails WHERE id > 10",
		"CREATE FUNCTION answer() RETURNS int DETERMINISTIC RETURN 42",
		"CREATE PROCEDURE reset_users() MODIFIES SQL DATA DELETE FROM users",
		"CREATE TRIGGER users_bi BEFORE INSERT ON users FOR EACH ROW SET NEW.email = LOWER(NEW.email)",
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	requireNoChanges(t, plan(t, dir))

	// The same with the file inspect writes now, which declares them all.
	inspectDir := t.TempDir()
	inspectInto(t, "mysql", cfg, []string{cfg["name"]}, inspectDir)
	requireNoChanges(t, plan(t, inspectDir))
}
