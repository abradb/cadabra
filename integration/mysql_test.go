//go:build integration

package integration

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/go-sql-driver/mysql"

	"github.com/abradb/cadabra/lang"
	mysqlprovider "github.com/abradb/cadabra/provider/mysql"
	"github.com/abradb/cadabra/schema"
)

const mysqlDefaultURL = "mysql://root:cadabra@localhost:3306/cadabra"

// MySQL has no enum types or schemas, so tables are written the way a MySQL user would:
// without a `schema` attribute.
const mysqlSchemaV1 = `
table "users" {
  column "id" {
    type        = serial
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
    type     = "varchar(20)"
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
  index "idx_users_age" {
    columns = ["age"]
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
    type     = integer
    not_null = true
  }
  column "title" {
    type     = "varchar(200)"
    not_null = true
  }
  column "body" {
    type = text
  }
  foreign_key "fk_posts_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
    on_delete   = "cascade"
  }
}
`

// V2 adds a column, drops a column, widens a column, adds an index and drops an index.
// posts.user_id has no declared index, so MySQL creates one for fk_posts_user; it must
// not show up as drift.
const mysqlSchemaV2 = `
table "users" {
  column "id" {
    type        = serial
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
    type     = "varchar(20)"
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
    type     = integer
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

var mysqlSeedSQL = []string{
	`CREATE TABLE customers (
	   id         int NOT NULL AUTO_INCREMENT PRIMARY KEY,
	   email      varchar(255) NOT NULL COMMENT 'Login email',
	   username   varchar(50) UNIQUE,
	   created_at timestamp NULL DEFAULT CURRENT_TIMESTAMP,
	   UNIQUE KEY idx_customers_email (email)
	 )`,
	`CREATE TABLE orders (
	   id          bigint NOT NULL AUTO_INCREMENT PRIMARY KEY,
	   customer_id int NOT NULL,
	   total       decimal(10,2),
	   KEY idx_orders_customer (customer_id),
	   CONSTRAINT total_non_negative CHECK (total >= 0),
	   CONSTRAINT fk_orders_customer FOREIGN KEY (customer_id) REFERENCES customers (id) ON DELETE CASCADE
	 )`,
}

// newMySQLDB creates an empty database for one test and drops it afterwards.
func newMySQLDB(t *testing.T) map[string]string {
	t.Helper()
	admin := adminConfig(t, "CADABRA_TEST_MYSQL_URL", "CADABRA_TEST_MYSQL_PORT", mysqlDefaultURL)
	name := uniqueDBName()

	db := mysqlOpen(t, withName(admin, ""))
	defer db.Close()
	if _, err := db.Exec(fmt.Sprintf("CREATE DATABASE `%s`", name)); err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		db := mysqlOpen(t, withName(admin, ""))
		defer db.Close()
		db.Exec(fmt.Sprintf("DROP DATABASE IF EXISTS `%s`", name))
	})
	return withName(admin, name)
}

func mysqlOpen(t *testing.T, cfg map[string]string) *sql.DB {
	t.Helper()
	mc, err := mysqlprovider.BuildConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	connector, err := mysql.NewConnector(mc)
	if err != nil {
		t.Fatal(err)
	}
	db := sql.OpenDB(connector)
	if err := db.Ping(); err != nil {
		t.Fatalf("connect to mysql: %v (%s)", err, composeHint)
	}
	return db
}

func TestMySQL_ApplyFromEmpty_ThenNoChanges(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, mysqlSchemaV1)

	first := plan(t, dir)
	requireOps(t, first, schema.OpCreateTable)
	apply(t, dir, first)

	requireNoChanges(t, plan(t, dir))
}

func TestMySQL_ModifySchema(t *testing.T) {
	cfg := newMySQLDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, mysqlSchemaV1)
	apply(t, dir, plan(t, dir))

	writeProject(t, dir, "mysql", cfg, mysqlSchemaV2)
	change := plan(t, dir)
	requireOps(t, change,
		schema.OpAddColumn,   // users.bio
		schema.OpDropColumn,  // posts.body
		schema.OpAlterColumn, // posts.title varchar(200) -> varchar(300)
		schema.OpAddIndex,    // idx_posts_title
		schema.OpDropIndex,   // idx_users_age
	)
	apply(t, dir, change)

	requireNoChanges(t, plan(t, dir))
}

func TestMySQL_InspectExistingDB_RoundTrip(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	for _, stmt := range mysqlSeedSQL {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	db.Close()

	dir := t.TempDir()
	// `cadabra inspect` defaults MySQL to the database named in the URL.
	inspected := inspectInto(t, "mysql", cfg, []string{cfg["name"]}, dir)
	if len(inspected.Tables) != 2 {
		t.Fatalf("inspect found %d tables, want 2", len(inspected.Tables))
	}
	requireInspected(t, inspected, inspectExpect{
		comments:    map[string]string{"customers.email": "Login email"},
		uniques:     []string{"customers.username"},
		checks:      []string{"orders.total_non_negative"},
		indexes:     []string{"customers.idx_customers_email", "orders.idx_orders_customer"},
		foreignKeys: []string{"orders.fk_orders_customer"},
	})

	if _, err := lang.ParseDir(dir); err != nil {
		t.Fatalf("inspected output does not parse: %v\n%s", err, readFile(t, filepath.Join(dir, "main.cadabra")))
	}
	result := plan(t, dir)
	if len(result.Operations) > 0 {
		t.Logf("inspected output:\n%s", readFile(t, filepath.Join(dir, "main.cadabra")))
	}
	requireNoChanges(t, result)
}
