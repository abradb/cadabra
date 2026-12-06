package mysql

import (
	"net"
	"testing"

	"github.com/go-sql-driver/mysql"
)

var reservedConfigs = []map[string]string{
	{"host": "db.internal", "port": "3307", "user": "app", "password": "simple", "name": "mydb"},
	{"host": "db.internal", "port": "3306", "user": "us@r:/?", "password": "p@ss:w/rd?x=1#)(tcp(evil:3306)/", "name": "my db"},
	{"host": "db.internal", "port": "3306", "user": "app", "password": "a@tcp(evil.example:3306)/x?", "name": "mydb"},
	{"host": "::1", "port": "3306", "user": "app", "password": "p w'\"\\", "name": "mydb"},
}

func TestBuildConfig_ReservedCharacters(t *testing.T) {
	for _, cfg := range reservedConfigs {
		mc := mustConfig(t, cfg)
		requireConfig(t, cfg, mc)

		// The driver re-parses the config when it is formatted as a DSN. Passwords and
		// database names must survive that too (go-sql-driver's DSN format can't hold a
		// ':' in the user name, which is why Connect passes the struct directly).
		if cfg["user"] == "app" {
			parsed, err := mysql.ParseDSN(mc.FormatDSN())
			if err != nil {
				t.Fatalf("ParseDSN(%q): %v", mc.FormatDSN(), err)
			}
			requireConfig(t, cfg, parsed)
		}
	}
}

func requireConfig(t *testing.T, cfg map[string]string, mc *mysql.Config) {
	t.Helper()
	wantAddr := net.JoinHostPort(cfg["host"], cfg["port"])
	if mc.Net != "tcp" || mc.Addr != wantAddr || mc.User != cfg["user"] || mc.Passwd != cfg["password"] || mc.DBName != cfg["name"] {
		t.Errorf("config %v became net=%q addr=%q user=%q password=%q db=%q",
			cfg, mc.Net, mc.Addr, mc.User, mc.Passwd, mc.DBName)
	}
	if !mc.ParseTime {
		t.Error("parseTime not set")
	}
	if mc.TLSConfig != "preferred" || !mc.AllowFallbackToPlaintext {
		t.Errorf("default TLS = %q (fallback %v), want preferred with fallback", mc.TLSConfig, mc.AllowFallbackToPlaintext)
	}
}

func mustConfig(t *testing.T, cfg map[string]string) *mysql.Config {
	t.Helper()
	mc, err := BuildConfig(cfg)
	if err != nil {
		t.Fatalf("BuildConfig(%v): %v", cfg, err)
	}
	return mc
}

func TestBuildConfig_Defaults(t *testing.T) {
	dsn := mustConfig(t, map[string]string{"name": "mydb"}).FormatDSN()
	if want := "root@tcp(localhost:3306)/mydb?allowFallbackToPlaintext=true&parseTime=true&tls=preferred"; dsn != want {
		t.Errorf("FormatDSN = %q, want %q", dsn, want)
	}
}

func TestHasSQLMode(t *testing.T) {
	mode := "REAL_AS_FLOAT,PIPES_AS_CONCAT,ANSI_QUOTES,IGNORE_SPACE,ONLY_FULL_GROUP_BY,ANSI"
	if !hasSQLMode(mode, "ANSI_QUOTES") || hasSQLMode("STRICT_TRANS_TABLES,NO_ANSI_QUOTES_X", "ANSI_QUOTES") || hasSQLMode("", "ANSI_QUOTES") {
		t.Error("hasSQLMode")
	}
}
