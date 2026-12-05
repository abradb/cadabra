//go:build integration

package integration

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/schema"
)

const pgDefaultURL = "postgres://cadabra:cadabra@localhost:5432/cadabra?sslmode=disable"

const pgSchemaV1 = `
enum "user_status" {
  values = ["active", "inactive"]
}

table "users" {
  column "id" {
    type        = bigint
    generated   = "always"
    primary_key = true
  }
  column "email" {
    type     = "varchar(255)"
    not_null = true
    comment  = "Primary email"
  }
  column "username" {
    type   = "varchar(50)"
    unique = true
  }
  column "status" {
    type     = "enum.user_status"
    not_null = true
    default  = "'active'"
  }
  column "age" {
    type = integer
  }
  column "created_at" {
    type    = timestamp
    default = "now()"
  }
  index "idx_users_email" {
    columns = ["email"]
    unique  = true
  }
  check "age_positive" {
    expr = "age > 0"
  }
  check "email_not_empty" {
    expr = "email <> ''"
  }
}

table "posts" {
  column "id" {
    type        = serial
    primary_key = true
  }
  column "user_id" {
    type     = bigint
    not_null = true
  }
  column "title" {
    type     = "varchar(200)"
    not_null = true
  }
  column "body" {
    type = text
  }
  index "idx_posts_user_id" {
    columns = ["user_id"]
  }
  foreign_key "fk_posts_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
    on_delete   = "cascade"
  }
}
`

// V2 adds a column, drops a column, widens a column, adds an index, drops an index
// and adds an enum value.
const pgSchemaV2 = `
enum "user_status" {
  values = ["active", "inactive", "suspended"]
}

table "users" {
  column "id" {
    type        = bigint
    generated   = "always"
    primary_key = true
  }
  column "email" {
    type     = "varchar(255)"
    not_null = true
    comment  = "Primary email"
  }
  column "username" {
    type   = "varchar(50)"
    unique = true
  }
  column "status" {
    type     = "enum.user_status"
    not_null = true
    default  = "'active'"
  }
  column "age" {
    type = integer
  }
  column "bio" {
    type = text
  }
  column "created_at" {
    type    = timestamp
    default = "now()"
  }
  index "idx_users_email" {
    columns = ["email"]
    unique  = true
  }
  check "age_positive" {
    expr = "age > 0"
  }
  check "email_not_empty" {
    expr = "email <> ''"
  }
}

table "posts" {
  column "id" {
    type        = serial
    primary_key = true
  }
  column "user_id" {
    type     = bigint
    not_null = true
  }
  column "title" {
    type     = "varchar(300)"
    not_null = true
  }
  index "idx_posts_title" {
    columns = ["title"]
  }
  foreign_key "fk_posts_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
    on_delete   = "cascade"
  }
}
`

const pgSeedSQL = `
CREATE TYPE order_status AS ENUM ('pending', 'shipped');

CREATE TABLE customers (
  id         serial PRIMARY KEY,
  email      varchar(255) NOT NULL,
  username   varchar(50) UNIQUE,
  created_at timestamp DEFAULT now()
);
COMMENT ON COLUMN customers.email IS 'Login email';
CREATE UNIQUE INDEX idx_customers_email ON customers (email);

CREATE TABLE orders (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  customer_id integer NOT NULL,
  status      order_status NOT NULL DEFAULT 'pending',
  total       numeric(10,2),
  CONSTRAINT total_non_negative CHECK (total >= 0),
  CONSTRAINT fk_orders_customer FOREIGN KEY (customer_id) REFERENCES customers (id) ON DELETE CASCADE
);
CREATE INDEX idx_orders_customer ON orders (customer_id);
`

// newPostgresDB creates an empty database for one test and drops it afterwards.
func newPostgresDB(t *testing.T) map[string]string {
	t.Helper()
	admin := adminConfig(t, "CADABRA_TEST_POSTGRES_URL", "CADABRA_TEST_POSTGRES_PORT", pgDefaultURL)
	if admin["sslmode"] == "" {
		admin["sslmode"] = "disable"
	}
	name := uniqueDBName()

	conn := pgConnect(t, admin)
	defer conn.Close(context.Background())
	if _, err := conn.Exec(context.Background(), fmt.Sprintf("CREATE DATABASE %q", name)); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		conn := pgConnect(t, admin)
		defer conn.Close(context.Background())
		conn.Exec(context.Background(), fmt.Sprintf("DROP DATABASE IF EXISTS %q WITH (FORCE)", name))
	})
	return withName(admin, name)
}

func pgConnect(t *testing.T, cfg map[string]string) *pgx.Conn {
	t.Helper()
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s",
		cfg["user"], cfg["password"], cfg["host"], cfg["port"], cfg["name"], cfg["sslmode"])
	conn, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect to postgres: %v (%s)", err, composeHint)
	}
	return conn
}

func TestPostgres_ApplyFromEmpty_ThenNoChanges(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgSchemaV1)

	first := plan(t, dir)
	requireOps(t, first, schema.OpCreateEnum, schema.OpCreateTable)
	apply(t, dir, first)

	requireNoChanges(t, plan(t, dir))
}

func TestPostgres_ModifySchema(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, pgSchemaV1)
	apply(t, dir, plan(t, dir))

	writeProject(t, dir, "postgres", cfg, pgSchemaV2)
	change := plan(t, dir)
	requireOps(t, change,
		schema.OpAddColumn,   // users.bio
		schema.OpDropColumn,  // posts.body
		schema.OpAlterColumn, // posts.title varchar(200) -> varchar(300)
		schema.OpAddIndex,    // idx_posts_title
		schema.OpDropIndex,   // idx_posts_user_id
		schema.OpAlterEnum,   // user_status + suspended
	)
	apply(t, dir, change)

	requireNoChanges(t, plan(t, dir))
}

func TestPostgres_InspectExistingDB_RoundTrip(t *testing.T) {
	cfg := newPostgresDB(t)
	conn := pgConnect(t, cfg)
	if _, err := conn.Exec(context.Background(), pgSeedSQL); err != nil {
		t.Fatalf("seed: %v", err)
	}
	conn.Close(context.Background())

	dir := t.TempDir()
	inspected := inspectInto(t, "postgres", cfg, []string{"public"}, dir)
	if len(inspected.Tables) != 2 {
		t.Fatalf("inspect found %d tables, want 2", len(inspected.Tables))
	}
	requireInspected(t, inspected, inspectExpect{
		enums:       map[string][]string{"order_status": {"pending", "shipped"}},
		comments:    map[string]string{"customers.email": "Login email"},
		identities:  map[string]string{"orders.id": "always"},
		uniques:     []string{"customers.username"},
		checks:      []string{"orders.total_non_negative"},
		indexes:     []string{"customers.idx_customers_email", "orders.idx_orders_customer"},
		foreignKeys: []string{"orders.fk_orders_customer"},
	})

	// The generated file must parse back cleanly...
	if _, err := lang.ParseDir(dir); err != nil {
		t.Fatalf("inspected output does not parse: %v\n%s", err, readFile(t, filepath.Join(dir, "main.cadabra")))
	}
	// ...and planning it against the same database must be a no-op.
	result := plan(t, dir)
	if len(result.Operations) > 0 {
		t.Logf("inspected output:\n%s", readFile(t, filepath.Join(dir, "main.cadabra")))
	}
	requireNoChanges(t, result)
}
