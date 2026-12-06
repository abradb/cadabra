package postgres

import (
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestBuildDSN_ReservedCharacters(t *testing.T) {
	cases := []map[string]string{
		{"host": "db.internal", "port": "5433", "user": "app", "password": "simple", "name": "mydb"},
		{"host": "db.internal", "port": "5432", "user": "us@r:/?#", "password": "p@ss:w/rd?x=1#frag%20&sslmode=disable", "name": "my db/x?y#z"},
		{"host": "db.internal", "port": "5432", "user": "app", "password": "a@evil.example:5432/x?", "name": "mydb"},
		{"host": "::1", "port": "5432", "user": "app", "password": "p w'\"\\", "name": "mydb"},
	}
	for _, cfg := range cases {
		dsn := buildDSN(cfg)
		pc, err := pgx.ParseConfig(dsn)
		if err != nil {
			t.Fatalf("ParseConfig(%q): %v", dsn, err)
		}
		if pc.Host != cfg["host"] || pc.Port == 0 || pc.User != cfg["user"] || pc.Password != cfg["password"] || pc.Database != cfg["name"] {
			t.Errorf("config %v parsed back as host=%q port=%d user=%q password=%q database=%q",
				cfg, pc.Host, pc.Port, pc.User, pc.Password, pc.Database)
		}
		if got := pc.RuntimeParams["sslmode"]; got != "" {
			t.Errorf("sslmode leaked into runtime params: %q", got)
		}
	}
}

func TestBuildDSN_Defaults(t *testing.T) {
	dsn := buildDSN(map[string]string{"name": "mydb"})
	if want := "postgres://postgres@localhost:5432/mydb?sslmode=prefer"; dsn != want {
		t.Errorf("buildDSN = %q, want %q", dsn, want)
	}
	dsn = buildDSN(map[string]string{"name": "mydb", "password": "x", "sslmode": "disable"})
	if want := "postgres://postgres:x@localhost:5432/mydb?sslmode=disable"; dsn != want {
		t.Errorf("buildDSN = %q, want %q", dsn, want)
	}
}
