//go:build integration

package integration

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/abradb/cadabra/provider"
)

// The test databases run with a certificate from ./integration/gencerts that is signed by
// a throwaway CA and valid for "localhost" only. Connecting to 127.0.0.1 therefore has a
// trusted certificate with the wrong hostname.

type tlsCase struct {
	name    string
	host    string
	sslmode string
	withCA  bool
	ok      bool
	tls     bool // the connection must be encrypted (checked only when ok)
}

var tlsCases = []tlsCase{
	{"disable is plaintext", "localhost", "disable", false, true, false},
	{"prefer encrypts when the server supports TLS", "localhost", "prefer", false, true, true},
	{"require encrypts without verifying", "127.0.0.1", "require", false, true, true},
	{"verify-ca accepts a trusted CA on any hostname", "127.0.0.1", "verify-ca", true, true, true},
	{"verify-ca rejects an untrusted CA", "localhost", "verify-ca", false, false, false},
	{"verify-full accepts the matching hostname", "localhost", "verify-full", true, true, true},
	{"verify-full rejects an untrusted CA", "localhost", "verify-full", false, false, false},
	{"verify-full rejects a hostname mismatch", "127.0.0.1", "verify-full", true, false, false},
}

// testCA returns the path of the test CA, or stops the test if the databases weren't
// started with TLS (or are external servers set through CADABRA_TEST_*_URL).
func testCA(t *testing.T, urlEnv string) string {
	t.Helper()
	if os.Getenv(urlEnv) != "" {
		t.Skipf("%s is set; TLS tests only run against the compose databases", urlEnv)
	}
	dir := os.Getenv("CADABRA_TEST_CERTS_DIR")
	if dir == "" {
		dir = ".certs"
	}
	path, err := filepath.Abs(filepath.Join(dir, "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("test CA not found at %s: start the databases with `make db-up`, which generates the certificates", path)
	}
	return path
}

func TestPostgres_TLSModes(t *testing.T) {
	ca := testCA(t, "CADABRA_TEST_POSTGRES_URL")
	admin := adminConfig(t, "CADABRA_TEST_POSTGRES_URL", "CADABRA_TEST_POSTGRES_PORT", pgDefaultURL)
	admin["sslmode"] = "disable"
	db := newPostgresDB(t)

	adminConn := pgConnect(t, admin)
	defer adminConn.Close(context.Background())

	for i, tc := range tlsCases {
		t.Run(tc.name, func(t *testing.T) {
			role := fmt.Sprintf("cadabra_tls_%d_%d", os.Getpid(), i)
			if _, err := adminConn.Exec(context.Background(), fmt.Sprintf("CREATE ROLE %q LOGIN PASSWORD 'tls-test'", role)); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				adminConn.Exec(context.Background(), fmt.Sprintf("DROP ROLE IF EXISTS %q", role))
			})

			cfg := map[string]string{"host": tc.host, "port": admin["port"], "user": role, "password": "tls-test", "name": db["name"], "sslmode": tc.sslmode}
			if tc.withCA {
				cfg["sslrootcert"] = ca
			}

			prov, err := provider.Get("postgres")
			if err != nil {
				t.Fatal(err)
			}
			err = prov.Connect(cfg)
			if !tc.ok {
				if err == nil {
					prov.Close()
					t.Fatalf("sslmode %s to %s connected, expected it to be refused", tc.sslmode, tc.host)
				}
				return
			}
			if err != nil {
				t.Fatalf("sslmode %s to %s: %v", tc.sslmode, tc.host, err)
			}
			defer prov.Close()

			var encrypted bool
			err = adminConn.QueryRow(context.Background(),
				`SELECT s.ssl FROM pg_stat_ssl s JOIN pg_stat_activity a USING (pid) WHERE a.usename = $1`, role).Scan(&encrypted)
			if err != nil {
				t.Fatalf("checking the connection's encryption: %v", err)
			}
			if encrypted != tc.tls {
				t.Errorf("sslmode %s: encrypted = %v, want %v", tc.sslmode, encrypted, tc.tls)
			}
		})
	}
}

func TestMySQL_TLSModes(t *testing.T) {
	ca := testCA(t, "CADABRA_TEST_MYSQL_URL")
	admin := adminConfig(t, "CADABRA_TEST_MYSQL_URL", "CADABRA_TEST_MYSQL_PORT", mysqlDefaultURL)
	db := newMySQLDB(t)

	adminDB := mysqlOpen(t, admin)
	defer adminDB.Close()

	for i, tc := range tlsCases {
		t.Run(tc.name, func(t *testing.T) {
			user := fmt.Sprintf("cadabra_tls_%d_%d", os.Getpid(), i)
			// Users created with REQUIRE NONE so plaintext (disable) is allowed; encryption
			// is checked from the server's session status below.
			stmts := []string{
				fmt.Sprintf("CREATE USER '%s'@'%%' IDENTIFIED BY 'tls-test'", user),
				fmt.Sprintf("GRANT ALL ON `%s`.* TO '%s'@'%%'", db["name"], user),
			}
			for _, stmt := range stmts {
				if _, err := adminDB.Exec(stmt); err != nil {
					t.Fatal(err)
				}
			}
			t.Cleanup(func() { adminDB.Exec(fmt.Sprintf("DROP USER IF EXISTS '%s'@'%%'", user)) })

			cfg := map[string]string{"host": tc.host, "port": admin["port"], "user": user, "password": "tls-test", "name": db["name"], "sslmode": tc.sslmode}
			if tc.withCA {
				cfg["sslrootcert"] = ca
			}

			prov, err := provider.Get("mysql")
			if err != nil {
				t.Fatal(err)
			}
			err = prov.Connect(cfg)
			if !tc.ok {
				if err == nil {
					prov.Close()
					t.Fatalf("sslmode %s to %s connected, expected it to be refused", tc.sslmode, tc.host)
				}
				return
			}
			if err != nil {
				t.Fatalf("sslmode %s to %s: %v", tc.sslmode, tc.host, err)
			}
			defer prov.Close()

			var cipher string
			err = adminDB.QueryRow(
				`SELECT s.VARIABLE_VALUE FROM performance_schema.status_by_thread s
				 JOIN performance_schema.threads t USING (THREAD_ID)
				 WHERE s.VARIABLE_NAME = 'Ssl_cipher' AND t.PROCESSLIST_USER = ?`, user).Scan(&cipher)
			if err != nil {
				t.Fatalf("checking the connection's encryption: %v", err)
			}
			if encrypted := cipher != ""; encrypted != tc.tls {
				t.Errorf("sslmode %s: encrypted = %v (cipher %q), want %v", tc.sslmode, encrypted, cipher, tc.tls)
			}
		})
	}
}
