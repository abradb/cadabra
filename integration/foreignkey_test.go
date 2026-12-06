//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

// Two tables with a foreign key of the same name, and multi-column keys whose column
// order differs from the referenced key's.
const pgForeignKeysSQL = `
CREATE TABLE parent (a integer, b integer, PRIMARY KEY (a, b));
CREATE TABLE child1 (
  x integer,
  y integer,
  CONSTRAINT fk_parent FOREIGN KEY (y, x) REFERENCES parent (b, a)
);
CREATE TABLE child2 (
  p integer,
  q integer,
  CONSTRAINT fk_parent FOREIGN KEY (p, q) REFERENCES parent (a, b) ON DELETE CASCADE ON UPDATE SET NULL
);
`

func TestPostgres_InspectForeignKeys(t *testing.T) {
	cfg := newPostgresDB(t)
	conn := pgConnect(t, cfg)
	if _, err := conn.Exec(context.Background(), pgForeignKeysSQL); err != nil {
		t.Fatalf("seed: %v", err)
	}
	conn.Close(context.Background())

	inspected, _ := inspectRoundTrip(t, "postgres", cfg, newPostgresDB(t), []string{"public"})
	want := map[string]string{
		"child1": "fk_parent (y,x) -> parent (b,a) on delete  on update ",
		"child2": "fk_parent (p,q) -> parent (a,b) on delete cascade on update set null",
	}
	for _, tbl := range inspected.Tables {
		w, ok := want[tbl.Name]
		if !ok {
			continue
		}
		if len(tbl.ForeignKeys) != 1 {
			t.Errorf("table %s: got %d foreign keys, want 1", tbl.Name, len(tbl.ForeignKeys))
			continue
		}
		if got := describeFK(tbl.ForeignKeys[0]); got != w {
			t.Errorf("table %s: got %s, want %s", tbl.Name, got, w)
		}
	}
}

func describeFK(fk *schema.ForeignKey) string {
	return fk.Name + " (" + strings.Join(fk.Columns, ",") + ") -> " + fk.References +
		" (" + strings.Join(fk.RefColumns, ",") + ") on delete " + fk.OnDelete + " on update " + fk.OnUpdate
}
