//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"
)

// Types without a generic equivalent must be inspected as native("...") with the full
// type, so the output parses, plans no changes and recreates the same columns.

const pgTypesSQL = `
CREATE TYPE mood AS ENUM ('sad', 'happy');
CREATE TABLE things (
  id         smallserial PRIMARY KEY,
  tags       text[],
  scores     integer[] NOT NULL DEFAULT '{}',
  span       interval,
  ip         inet,
  price      numeric(10,2) DEFAULT 0,
  whole      numeric(12),
  ratio      double precision,
  at         timestamptz(3) DEFAULT now(),
  at_local   timestamp,
  code       character(2),
  name       varchar,
  doc        jsonb DEFAULT '{}'::jsonb,
  bits       bit(8),
  feeling    mood DEFAULT 'happy',
  active     boolean NOT NULL DEFAULT true,
  total      integer GENERATED ALWAYS AS (id * 2) STORED
);
`

func TestPostgres_InspectTypes(t *testing.T) {
	cfg := newPostgresDB(t)
	conn := pgConnect(t, cfg)
	if _, err := conn.Exec(context.Background(), pgTypesSQL); err != nil {
		t.Fatalf("seed: %v", err)
	}
	conn.Close(context.Background())

	inspected, out := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
	for _, want := range []string{
		`type = native("smallserial")`,
		`type = native("text[]")`,
		`type = native("integer[]")`,
		`type = native("interval")`,
		`type = native("inet")`,
		`type = native("bit(8)")`,
		`type = "numeric(10,2)"`,
		`type = "numeric(12,0)"`,
		`type = "timestamptz(3)"`,
		`type = "char(2)"`,
		`type = "enum.mood"`,
	} {
		if !strings.Contains(out, unaligned(want)) {
			t.Errorf("inspect output is missing %s:\n%s", want, out)
		}
	}
	if len(inspected.Warnings) != 1 || !strings.Contains(inspected.Warnings[0], `"total"`) {
		t.Errorf("expected a warning about the generated column, got %v", inspected.Warnings)
	}
}

var mysqlTypesSQL = []string{
	`CREATE TABLE things (
	   id        int unsigned NOT NULL AUTO_INCREMENT PRIMARY KEY,
	   small     tinyint,
	   counter   bigint unsigned NOT NULL DEFAULT 0,
	   created   datetime NOT NULL DEFAULT CURRENT_TIMESTAMP,
	   precise   datetime(3),
	   price     decimal(10,2) NOT NULL DEFAULT 0.00,
	   whole     decimal(12,0),
	   kind      enum('a','b') NOT NULL DEFAULT 'a',
	   body      mediumtext,
	   doc       json,
	   active    boolean NOT NULL DEFAULT true,
	   archived  tinyint(1) DEFAULT 0,
	   code      char(2)
	 )`,
}

func TestMySQL_InspectTypes(t *testing.T) {
	cfg := newMySQLDB(t)
	db := mysqlOpen(t, cfg)
	for _, stmt := range mysqlTypesSQL {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	db.Close()

	_, out := inspectRoundTrip(t, "mysql", cfg, newMySQLDB(t), []string{cfg["name"]})
	for _, want := range []string{
		`type = native("int unsigned")`,
		`generated = "by_default"`,
		`type = native("tinyint")`,
		`type = native("bigint unsigned")`,
		`type = native("datetime")`,
		`type = native("datetime(3)")`,
		`type = "enum.kind"`,
		`type = native("mediumtext")`,
		`type = "numeric(10,2)"`,
		`default = "true"`,
		`default = "false"`,
	} {
		if !strings.Contains(out, unaligned(want)) {
			t.Errorf("inspect output is missing %s:\n%s", want, out)
		}
	}
}
