package planner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/schema"
)

// Converting a pg_dump schema gives files that validate and plan.
func TestConvertedPgDumpValidatesAndPlans(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "lang", "testdata", "pg_dump.sql"))
	if err != nil {
		t.Fatal(err)
	}
	converted, err := lang.ParseSQL(string(src))
	if err != nil {
		t.Fatal(err)
	}
	converted.Database = schema.DatabaseConfig{Type: "postgres", Config: map[string]string{"name": "app"}}

	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "schema.cadabra"))
	if err != nil {
		t.Fatal(err)
	}
	if err := lang.WriteSchema(converted, f); err != nil {
		t.Fatal(err)
	}
	f.Close()

	parsed, err := lang.ParseDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := schema.Validate(parsed); err != nil {
		t.Fatalf("converted schema does not validate: %v", err)
	}

	result, err := (&Planner{SchemaDir: dir, SQLOnly: true}).GeneratePlan()
	if err != nil {
		t.Fatal(err)
	}
	if result.Summary.TablesToCreate != 4 || result.Summary.EnumsToCreate != 2 || result.Summary.SchemasToCreate != 1 {
		t.Errorf("summary = %+v", result.Summary)
	}
	sql := strings.Join(result.SQL, "\n")
	for _, want := range []string{
		`CREATE TYPE "order_status" AS ENUM ('pending', 'paid', 'shipped', 'it''s; odd');`,
		`"email" VARCHAR(255) NOT NULL`,
		`"id" BIGINT GENERATED ALWAYS AS IDENTITY NOT NULL`,
		`"status" "order_status" NOT NULL DEFAULT 'pending'`,
		`CREATE SCHEMA IF NOT EXISTS "billing";`,
		`CREATE TABLE "billing"."invoices"`,
		`"state" "billing"."invoice_state" NOT NULL DEFAULT 'open'`,
		`"billing_state" "billing"."invoice_state"`,
		`REFERENCES "orders" ("id")`,
	} {
		if !strings.Contains(sql, want) {
			t.Errorf("SQL lacks %q:\n%s", want, sql)
		}
	}
}
