//go:build integration

package integration

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/planner"
	"github.com/abradb/cadabra/schema"
	"github.com/abradb/cadabra/visualize"
)

// vizSchema has required, optional, one-to-one and identifying foreign keys, one to
// another schema (database, on MySQL), and a view.
const vizSchema = `
table "users" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "email" {
    type     = "varchar(100)"
    not_null = true
    unique   = true
  }
  column "manager_id" {
    type = integer
  }
  foreign_key "fk_users_manager" {
    columns     = ["manager_id"]
    references  = "users"
    ref_columns = ["id"]
  }
}

table "profiles" {
  column "user_id" {
    type        = integer
    primary_key = true
  }
  foreign_key "fk_profiles_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
  }
}

table "posts" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "author_id" {
    type     = integer
    not_null = true
  }
  column "editor_id" {
    type = integer
  }
  foreign_key "fk_posts_author" {
    columns     = ["author_id"]
    references  = "users"
    ref_columns = ["id"]
  }
  foreign_key "fk_posts_editor" {
    columns     = ["editor_id"]
    references  = "users"
    ref_columns = ["id"]
  }
}

view "post_authors" {
  as = "SELECT p.id, u.email FROM posts p JOIN users u ON u.id = p.author_id"
}
`

// vizOtherSchema adds a table in schema (database) name, referencing public.users.
func vizOtherSchema(name string) string {
	return fmt.Sprintf(`
table "orders" {
  schema = %q
  column "id" {
    type        = integer
    primary_key = true
  }
  column "user_id" {
    type     = integer
    not_null = true
  }
  foreign_key "fk_orders_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_schema  = "public"
    ref_columns = ["id"]
  }
}
`, name)
}

// relationships returns the relationship lines of a Mermaid diagram, sorted.
func relationships(t *testing.T, d *visualize.Diagram) []string {
	t.Helper()
	var b bytes.Buffer
	if err := visualize.WriteMermaid(&b, d); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(b.String(), "\n") {
		if strings.Contains(line, " : ") {
			out = append(out, strings.TrimSpace(line))
		}
	}
	sort.Strings(out)
	return out
}

// requireSameDiagram draws the schema files in dir and the database cfg, and requires
// the same relationships: what visualize --from-db reads agrees with the files.
func requireSameDiagram(t *testing.T, dir, providerType string, cfg map[string]string, opts visualize.Options, want []string) {
	t.Helper()
	declared, err := lang.ParseDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fromFiles := relationships(t, visualize.Build(declared, opts))
	s, err := planner.ReadDatabase(schema.DatabaseConfig{Type: providerType, Config: cfg},
		planner.DeclaredSchemaNames(declared), opts.Views, nil)
	if err != nil {
		t.Fatalf("reading the database: %v", err)
	}
	s.Database = declared.Database
	fromDB := relationships(t, visualize.Build(s, opts))
	if strings.Join(fromFiles, "\n") != strings.Join(fromDB, "\n") {
		t.Errorf("the database draws differently from the files:\nfiles:\n%s\ndatabase:\n%s",
			strings.Join(fromFiles, "\n"), strings.Join(fromDB, "\n"))
	}
	sort.Strings(want)
	if strings.Join(fromDB, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(fromDB, "\n"), strings.Join(want, "\n"))
	}
}

func TestPostgres_Visualize_FromDB(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, vizSchema+vizOtherSchema("billing"))
	applyAndConverge(t, dir)

	// The database refuses every write from here on, so reading it must not write.
	conn := pgConnect(t, cfg)
	if _, err := conn.Exec(context.Background(), fmt.Sprintf("ALTER DATABASE %q SET default_transaction_read_only = on", cfg["name"])); err != nil {
		t.Fatal(err)
	}
	conn.Close(context.Background())

	requireSameDiagram(t, dir, "postgres", cfg, visualize.Options{Views: true}, []string{
		`"public.posts" }o..o{ "public.post_authors" : "reads"`,
		`"public.users" ||--o| "public.profiles" : "user_id"`,
		`"public.users" ||..o{ "billing.orders" : "user_id"`,
		`"public.users" ||..o{ "public.posts" : "author_id"`,
		`"public.users" |o..o{ "public.posts" : "editor_id"`,
		`"public.users" |o..o{ "public.users" : "manager_id"`,
		`"public.users" }o..o{ "public.post_authors" : "reads"`,
	})
	requireSameDiagram(t, dir, "postgres", cfg, visualize.Options{Schemas: []string{"billing"}}, nil)
}

// TestPostgres_Visualize_LockTimeout reads the database while another session holds an
// ACCESS EXCLUSIVE lock on a table, as a running ALTER TABLE does: visualize gives up
// after plan's lock timeout instead of waiting.
func TestPostgres_Visualize_LockTimeout(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, vizSchema)
	applyAndConverge(t, dir)

	ctx := context.Background()
	conn := pgConnect(t, cfg)
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "LOCK TABLE users IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	_, err = planner.ReadDatabase(schema.DatabaseConfig{Type: "postgres", Config: cfg}, []string{"public"}, true, nil)
	if err == nil || !strings.Contains(err.Error(), "lock timeout") {
		t.Fatalf("expected a lock timeout, got %v", err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("gave up after %v", d)
	}
}

func TestPostgres_Visualize_Diff(t *testing.T) {
	cfg := newPostgresDB(t)
	dir := t.TempDir()
	writeProject(t, dir, "postgres", cfg, vizSchema)
	applyAndConverge(t, dir)

	// Drop profiles, add a column and a table, change a type.
	changed := strings.NewReplacer(`table "profiles" {`, `table "comments" {`, `type     = "varchar(100)"`, `type     = "varchar(200)"`).
		Replace(vizSchema)
	changed = strings.Replace(changed, `  column "editor_id" {`, `  column "title" {
    type = text
  }
  column "editor_id" {`, 1)
	if err := os.WriteFile(filepath.Join(dir, "schema.cadabra"), []byte(changed), 0o644); err != nil {
		t.Fatal(err)
	}
	declared, err := lang.ParseDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	result := plan(t, dir)
	d := visualize.BuildDiff(declared, result.Operations, visualize.Options{Views: true})
	var b bytes.Buffer
	if err := visualize.WriteMermaid(&b, d); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"comments"["comments (new)"] {`,
		`"profiles"["profiles (dropped)"] {`,
		`"posts"["posts (changed)"] {`,
		`text title "added"`,
		`"users"["users (changed)"] {`,
		`varchar(200) email UK "not null, changed from varchar(100)"`,
		`"users" ||--o| "profiles" : "user_id (dropped)"`,
		`"users" ||--o| "comments" : "user_id (new)"`,
		// PostgreSQL can't change the type of a column a view uses, so plan rebuilds it.
		`"post_authors"["post_authors (view) (changed)"]`,
	} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("missing %s in:\n%s", want, b.String())
		}
	}
}

func TestMySQL_Visualize_FromDB(t *testing.T) {
	cfg := newMySQLDB(t)
	other := cfg["name"] + "_billing"
	admin := mysqlOpen(t, withName(cfg, ""))
	defer admin.Close()
	if _, err := admin.Exec(fmt.Sprintf("CREATE DATABASE `%s`", other)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db := mysqlOpen(t, withName(cfg, ""))
		defer db.Close()
		db.Exec(fmt.Sprintf("DROP DATABASE IF EXISTS `%s`", other))
	})
	dir := t.TempDir()
	writeProject(t, dir, "mysql", cfg, vizSchema+vizOtherSchema(other))
	applyAndConverge(t, dir)

	db := cfg["name"]
	// The connected database is shown, and named in IDs, by its name, not as public.
	requireSameDiagram(t, dir, "mysql", cfg, visualize.Options{Views: true, DatabaseName: db}, []string{
		fmt.Sprintf(`"%[1]s.posts" }o..o{ "%[1]s.post_authors" : "reads"`, db),
		fmt.Sprintf(`"%[1]s.users" ||--o| "%[1]s.profiles" : "user_id"`, db),
		fmt.Sprintf(`"%s.users" ||..o{ "%s.orders" : "user_id"`, db, other),
		fmt.Sprintf(`"%[1]s.users" ||..o{ "%[1]s.posts" : "author_id"`, db),
		fmt.Sprintf(`"%[1]s.users" |o..o{ "%[1]s.posts" : "editor_id"`, db),
		fmt.Sprintf(`"%[1]s.users" |o..o{ "%[1]s.users" : "manager_id"`, db),
		fmt.Sprintf(`"%[1]s.users" }o..o{ "%[1]s.post_authors" : "reads"`, db),
	})

	// --schema names the connected database by its name, which MySQL reads as public,
	// alone and with the other database, keeping the foreign key between them.
	mysqlDB := schema.DatabaseConfig{Type: "mysql", Config: cfg}
	for _, tc := range []struct {
		schemas []string
		want    string
	}{
		{[]string{db}, ""},
		{[]string{db, other}, fmt.Sprintf(`"%s.users" ||..o{ "%s.orders" : "user_id"`, db, other)},
	} {
		s, err := planner.ReadDatabase(mysqlDB, tc.schemas, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		s.Database = mysqlDB
		d := visualize.Build(s, visualize.Options{DatabaseName: db, Schemas: tc.schemas})
		var names []string
		for _, n := range d.Nodes {
			names = append(names, n.Name)
		}
		wantNames := "posts profiles users"
		if len(tc.schemas) == 2 {
			wantNames = "orders posts profiles users"
		}
		if strings.Join(names, " ") != wantNames {
			t.Errorf("--schema %v drew %v, want %s", tc.schemas, names, wantNames)
		}
		var all bytes.Buffer
		for _, write := range []func(io.Writer, *visualize.Diagram) error{visualize.WriteMermaid, visualize.WriteDOT, visualize.WriteSVG} {
			if err := write(&all, d); err != nil {
				t.Fatal(err)
			}
		}
		if strings.Contains(all.String(), "public") {
			t.Errorf("--schema %v shows the database as public:\n%s", tc.schemas, all.String())
		}
		if len(tc.schemas) == 2 && !strings.Contains(strings.Join(relationships(t, d), "\n"), tc.want) {
			t.Errorf("--schema %v lost the foreign key between the databases:\n%s", tc.schemas, strings.Join(relationships(t, d), "\n"))
		}
	}

	// The connected database is shown by its name.
	s, err := planner.ReadDatabase(schema.DatabaseConfig{Type: "mysql", Config: cfg}, []string{"public"}, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Database = schema.DatabaseConfig{Type: "mysql", Config: cfg}
	var b bytes.Buffer
	if err := visualize.WriteMermaid(&b, visualize.Build(s, visualize.Options{DatabaseName: db, Columns: visualize.ColumnsNone})); err != nil {
		t.Fatal(err)
	}
	if want := "erDiagram\n    \"posts\"\n    \"profiles\"\n    \"users\"\n"; !strings.HasPrefix(b.String(), want) {
		t.Errorf("got:\n%s", b.String())
	}
}
