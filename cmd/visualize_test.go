package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// vizProject writes a PostgreSQL project with two tables, a foreign key between them
// and a view, whose db block points at a port nothing listens on: visualize must draw
// the files without connecting.
func vizProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		"db.cadabra": `db "postgres" {
  host = "127.0.0.1"
  port = 1
  name = "app"
}
`,
		"schema.cadabra": `table "users" {
  column "id" {
    type        = integer
    primary_key = true
  }
}
table "posts" {
  column "id" {
    type        = integer
    primary_key = true
  }
  column "user_id" {
    type     = integer
    not_null = true
  }
  foreign_key "fk_posts_user" {
    columns     = ["user_id"]
    references  = "users"
    ref_columns = ["id"]
  }
}
view "recent_posts" {
  as = "SELECT id FROM posts"
}
`,
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

const vizMermaid = `erDiagram
    "posts" {
        integer id PK
        integer user_id FK "not null"
    }
    "users" {
        integer id PK
    }
    "users" ||..o{ "posts" : "user_id"
`

func TestVisualize_DefaultMermaid(t *testing.T) {
	dir := vizProject(t)
	code, stdout, stderr := runWithOutput(t, "visualize", "--schema-dir", dir)
	if code != 0 || stdout != vizMermaid || stderr != "" {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
}

func TestVisualize_Flags(t *testing.T) {
	dir := vizProject(t)
	code, stdout, stderr := runWithOutput(t, "visualize", "--schema-dir", dir, "--views", "--columns", "keys",
		"--exclude", "users")
	want := `erDiagram
    "posts" {
        integer id PK
        integer user_id FK "not null"
    }
    "recent_posts"["recent_posts (view)"]
    "posts" }o..o{ "recent_posts" : "reads"
`
	if code != 0 || stdout != want {
		t.Errorf("exit %d\nstdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}

	code, stdout, _ = runWithOutput(t, "visualize", "--schema-dir", dir, "--format", "dot", "--table", "u*")
	if code != 0 || !strings.HasPrefix(stdout, "digraph schema {") || strings.Contains(stdout, "posts") {
		t.Errorf("exit %d\nstdout:\n%s", code, stdout)
	}

	code, stdout, _ = runWithOutput(t, "visualize", "--schema-dir", dir, "--format", "svg")
	if code != 0 || !strings.HasPrefix(stdout, "<svg ") {
		t.Errorf("exit %d\nstdout:\n%s", code, stdout)
	}
}

func TestVisualize_OutputFile(t *testing.T) {
	dir := vizProject(t)
	out := t.TempDir()
	for _, tc := range []struct {
		file, prefix string
	}{
		{"schema.mmd", "erDiagram\n"},
		{"schema.md", "```mermaid\nerDiagram\n"},
		{"schema.dot", "digraph schema {\n"},
		{"schema.gv", "digraph schema {\n"},
		{"schema.svg", "<svg "},
		{"schema.txt", "erDiagram\n"},
	} {
		path := filepath.Join(out, tc.file)
		code, stdout, stderr := runWithOutput(t, "visualize", "--schema-dir", dir, "-o", path)
		if code != 0 || stdout != "" || !strings.Contains(stderr, "Diagram written to "+path) {
			t.Errorf("%s: exit %d\nstdout:\n%s\nstderr:\n%s", tc.file, code, stdout, stderr)
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil || !strings.HasPrefix(string(data), tc.prefix) {
			t.Errorf("%s: %v\n%s", tc.file, err, data)
		}
	}
	data, _ := os.ReadFile(filepath.Join(out, "schema.md"))
	if want := "```mermaid\n" + vizMermaid + "```\n"; string(data) != want {
		t.Errorf("schema.md:\n%s", data)
	}
}

func TestVisualize_UsageErrors(t *testing.T) {
	dir := vizProject(t)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--format", "png"}, `--format: unknown format "png"`},
		{[]string{"--format", "dot", "-o", "x.svg"}, "--format dot doesn't match the extension of x.svg"},
		{[]string{"--columns", "some"}, `--columns: unknown value "some"`},
		{[]string{"--table", "[a-"}, `--table: invalid pattern "[a-"`},
		{[]string{"--exclude", "["}, `--exclude: invalid pattern "["`},
		{[]string{"--diff", "--from-db"}, "--diff draws the schema files against the database"},
		{[]string{"--diff", "--url", "postgres://localhost/x"}, "--diff draws the schema files against the database"},
		{[]string{"extra"}, "unknown command"},
	} {
		args := append([]string{"visualize", "--schema-dir", dir}, tc.args...)
		code, stdout, stderr := runWithOutput(t, args...)
		if code != 1 || stdout != "" || !strings.Contains(stderr, tc.want) || !strings.Contains(stderr, "Usage:") {
			t.Errorf("%v: exit %d\nstdout:\n%s\nstderr:\n%s", tc.args, code, stdout, stderr)
		}
	}
	if _, err := os.Stat("x.svg"); err == nil {
		t.Error("a usage error should write no file")
	}
}

// TestVisualize_InvalidSchema fails as validate does, and writes no file.
func TestVisualize_InvalidSchema(t *testing.T) {
	dir := vizProject(t)
	if err := os.WriteFile(filepath.Join(dir, "bad.cadabra"), []byte(`table "c" {
  column "id" {
    type = integer
  }
  foreign_key "fk" {
    columns     = ["id"]
    references  = "missing"
    ref_columns = ["id"]
  }
}
`), 0o644); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "out.svg")
	code, _, stderr := runWithOutput(t, "visualize", "--schema-dir", dir, "-o", path)
	if code != 1 || !strings.Contains(stderr, "invalid schema") {
		t.Errorf("exit %d\nstderr:\n%s", code, stderr)
	}
	if _, err := os.Stat(path); err == nil {
		t.Error("no file should be written")
	}
}

// TestVisualize_FromDBConnectError reads the db block and fails to connect, without
// printing the password.
func TestVisualize_FromDBConnectError(t *testing.T) {
	dir := vizProject(t)
	code, _, stderr := runWithOutput(t, "visualize", "--schema-dir", dir, "--from-db")
	if code != 1 || !strings.Contains(stderr, "127.0.0.1") {
		t.Errorf("exit %d\nstderr:\n%s", code, stderr)
	}
	code, _, stderr = runWithOutput(t, "visualize", "--url", "postgres://u:s3cret@127.0.0.1:1/app?sslmode=disable")
	if code != 1 || strings.Contains(stderr, "s3cret") || !strings.Contains(stderr, "127.0.0.1") {
		t.Errorf("exit %d\nstderr:\n%s", code, stderr)
	}
}

// TestVisualize_RefusesSchemaFiles never writes the diagram over a schema file.
func TestVisualize_RefusesSchemaFiles(t *testing.T) {
	dir := vizProject(t)
	schemaFile := filepath.Join(dir, "schema.cadabra")
	before, err := os.ReadFile(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "diagram.mmd")
	if err := os.Symlink(schemaFile, link); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ out, want string }{
		{schemaFile, "would overwrite a schema file"},
		{filepath.Join(t.TempDir(), "new.CADABRA"), "would overwrite a schema file"},
		{link, "is the schema file"},
	} {
		code, _, stderr := runWithOutput(t, "visualize", "--schema-dir", dir, "-o", tc.out)
		if code != 1 || !strings.Contains(stderr, tc.want) {
			t.Errorf("-o %s: exit %d\nstderr:\n%s", tc.out, code, stderr)
		}
	}
	after, _ := os.ReadFile(schemaFile)
	if string(after) != string(before) {
		t.Error("the schema file was changed")
	}
}
