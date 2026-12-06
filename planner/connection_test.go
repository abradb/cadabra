package planner

import (
	"errors"
	"strings"
	"testing"

	"github.com/abradb/cadabra/schema"
)

func TestConnectionSummary(t *testing.T) {
	got := ConnectionSummary(schema.DatabaseConfig{Type: "postgres", Config: map[string]string{
		"name": "app", "host": "db.internal", "user": "deploy", "password": "hunter2", "sslmode": "verify-full",
		"sslrootcert": "/etc/ca.pem",
	}})
	want := `postgres database "app" on db.internal:5432 as user "deploy" (sslmode verify-full, sslrootcert /etc/ca.pem)`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}

	got = ConnectionSummary(schema.DatabaseConfig{Type: "mysql", Config: map[string]string{"name": "app", "password": "hunter2"}})
	want = `mysql database "app" on localhost:3306 as user "root" (sslmode prefer)`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if strings.Contains(got, "hunter2") {
		t.Error("summary contains the password")
	}
}

// The hint comes from the error, not from the names pgx repeats in it: a database name
// with 28000 in it (an SQLSTATE) or a user named like TLS settings doesn't change it.
func TestConnectHint_IgnoresSettingsInMessage(t *testing.T) {
	db := schema.DatabaseConfig{Type: "postgres", Config: map[string]string{"name": "cadabra_it_1796589941028000", "user": "ssl_tls", "password": "x"}}
	for msg, want := range map[string]string{
		"failed to connect to `host=localhost user=ssl_tls database=cadabra_it_1796589941028000`: dial error (dial tcp 127.0.0.1:1: connect: connection refused)":   "Check that the database server is running",
		"failed to connect to `host=localhost user=ssl_tls database=x`: server error (FATAL: password authentication failed for user \"ssl_tls\" (SQLSTATE 28P01))": "Check user and password",
		"failed to connect to `host=localhost user=u database=x`: server error (FATAL: database \"x\" does not exist (SQLSTATE 3D000))":                             "doesn't exist on the server",
		"failed to connect to `host=localhost user=u database=x`: tls error (x509: certificate signed by unknown authority)":                                        "Check sslmode and sslrootcert",
	} {
		if got := connectHint(db, errors.New(msg)); !strings.Contains(got, want) {
			t.Errorf("%s:\n  hint %q, want %q", msg, got, want)
		}
	}
}

// MySQL's error 1044 also says access denied for user, but the password was accepted:
// the hint is about the database, not the password.
func TestConnectHint_MySQLDatabaseAccess(t *testing.T) {
	db := schema.DatabaseConfig{Type: "mysql", Config: map[string]string{"name": "app", "user": "app", "password": "x"}}
	for msg, want := range map[string]string{
		"Error 1044 (42000): Access denied for user 'app'@'%' to database 'app'":              `The user may not use the database "app"`,
		"Error 1045 (28000): Access denied for user 'app'@'172.17.0.1' (using password: YES)": "Check user and password",
	} {
		if got := connectHint(db, errors.New(msg)); !strings.Contains(got, want) {
			t.Errorf("%s:\n  hint %q, want %q", msg, got, want)
		}
	}
}
