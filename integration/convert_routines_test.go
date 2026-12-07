//go:build integration

package integration

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abradb/cadabra/lang"
)

// convertedPlansNoChanges converts dump, requires that it plans no changes against the
// database it came from, and that applied to a fresh database, it converges.
func convertedPlansNoChanges(t *testing.T, providerType string, cfg, fresh map[string]string, dump string) string {
	t.Helper()
	converted, err := lang.ParseSQL(dump)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := lang.WriteSchema(converted, &out); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeProject(t, dir, providerType, cfg, out.String())
	if result := plan(t, dir); len(result.Operations) > 0 {
		t.Fatalf("expected no changes against the dumped database, got:\n%s\nSQL:\n%s\nconverted:\n%s",
			describeOps(result.Operations), strings.Join(result.SQL, "\n"), out.String())
	}
	freshDir := t.TempDir()
	writeProject(t, freshDir, providerType, fresh, out.String())
	applyAndConverge(t, freshDir)
	return strings.Join(converted.Warnings, "\n")
}

// Functions, procedures and triggers converted from pg_dump output plan no changes
// against the database the dump came from.
func TestPostgres_ConvertRoutines(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "lang", "testdata", "pg_dump_routines.sql"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := newPostgresDB(t)
	var dump []string
	for _, line := range strings.Split(string(src), "\n") {
		if !strings.HasPrefix(line, `\`) && !strings.HasPrefix(line, "SET ") {
			dump = append(dump, line)
		}
	}
	conn := pgConnect(t, cfg)
	if _, err := conn.PgConn().Exec(context.Background(), strings.Join(dump, "\n")).ReadAll(); err != nil {
		t.Fatalf("loading the dump: %v", err)
	}
	conn.Close(context.Background())
	warnings := convertedPlansNoChanges(t, "postgres", cfg, newPostgresDB(t), string(src))
	if !strings.Contains(warnings, "app.answer") {
		t.Errorf("warnings:\n%s", warnings)
	}
}

// mysqlScript runs the statements of a script the mysql client reads, with its
// DELIMITER lines, one at a time.
func mysqlScript(t *testing.T, cfg map[string]string, script string) {
	t.Helper()
	db := mysqlOpen(t, cfg)
	defer db.Close()
	delimiter := ";"
	var stmt strings.Builder
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(line, "DELIMITER ") {
			delimiter = strings.TrimSpace(strings.TrimPrefix(line, "DELIMITER "))
			continue
		}
		stmt.WriteString(line + "\n")
		if text := strings.TrimSpace(stmt.String()); strings.HasSuffix(text, delimiter) {
			text = strings.TrimSpace(strings.TrimSuffix(text, delimiter))
			stmt.Reset()
			if text == "" || strings.HasPrefix(text, "--") && !strings.Contains(text, "\n") {
				continue
			}
			if _, err := db.Exec(text); err != nil {
				t.Fatalf("%v, in: %s", err, text)
			}
		}
	}
}

// Routines and triggers converted from mysqldump output, with its DELIMITER lines and
// versioned comments, plan no changes against the database the dump came from.
func TestMySQL_ConvertRoutines(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "lang", "testdata", "mysqldump_routines.sql"))
	if err != nil {
		t.Fatal(err)
	}
	cfg := newMySQLDB(t)
	mysqlScript(t, cfg, string(src))
	if warnings := convertedPlansNoChanges(t, "mysql", cfg, newMySQLDB(t), string(src)); warnings != "" {
		t.Errorf("warnings:\n%s", warnings)
	}
}
