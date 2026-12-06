package postgres

import (
	"net/url"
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
		dsn := BuildDSN(cfg)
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
	dsn := BuildDSN(map[string]string{"name": "mydb"})
	if want := "postgres://postgres@localhost:5432/mydb?sslmode=prefer"; dsn != want {
		t.Errorf("BuildDSN = %q, want %q", dsn, want)
	}
	dsn = BuildDSN(map[string]string{"name": "mydb", "password": "x", "sslmode": "disable"})
	if want := "postgres://postgres:x@localhost:5432/mydb?sslmode=disable"; dsn != want {
		t.Errorf("BuildDSN = %q, want %q", dsn, want)
	}
}

func TestBuildDSN_TLSOptions(t *testing.T) {
	dsn := BuildDSN(map[string]string{
		"host": "db.example.com", "name": "mydb", "sslmode": "verify-full",
		"sslrootcert": "/etc/ssl/ca dir/root.pem", "sslcert": "/c.crt", "sslkey": "/c.key",
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	for key, want := range map[string]string{"sslmode": "verify-full", "sslrootcert": "/etc/ssl/ca dir/root.pem", "sslcert": "/c.crt", "sslkey": "/c.key"} {
		if q.Get(key) != want {
			t.Errorf("%s = %q, want %q (dsn %s)", key, q.Get(key), want, dsn)
		}
	}

	// pgx turns verify-full into hostname verification. With no sslrootcert it uses the
	// system's trusted CAs.
	pc, err := pgx.ParseConfig(BuildDSN(map[string]string{"host": "db.example.com", "name": "mydb", "sslmode": "verify-full"}))
	if err != nil {
		t.Fatal(err)
	}
	if pc.TLSConfig == nil || pc.TLSConfig.InsecureSkipVerify || pc.TLSConfig.ServerName != "db.example.com" || pc.TLSConfig.RootCAs != nil {
		t.Errorf("verify-full TLS config = %+v", pc.TLSConfig)
	}
	if len(pc.Fallbacks) != 0 {
		t.Error("verify-full must not fall back to plaintext")
	}
}
