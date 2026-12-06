//go:build integration

package integration

import (
	"errors"
	"strings"
	"testing"

	"github.com/abradb/cadabra/planner"
)

const connectSchema = `
table "t" {
  column "id" {
    type = integer
  }
}
`

// A failed connection says what was tried, without the password, and what to check.
func testConnectErrors(t *testing.T, providerType string, cfg map[string]string) {
	tests := []struct {
		name     string
		override map[string]string
		want     string
	}{
		{"wrong password", map[string]string{"password": "wrong-Pa55-xyz"}, "Check user and password"},
		{"unknown database", map[string]string{"name": "cadabra_no_such_db"}, `The database "cadabra_no_such_db" doesn't exist`},
		// The test databases are named after the time, cadabra_it_<nanoseconds>, which
		// on a clock with microsecond resolution ends in 000 and so has 28000, an
		// SQLSTATE, in it one time in a hundred. Pin such a name: pgx repeats it in its
		// error, and it must not decide the hint.
		{"nothing listening", map[string]string{"port": "1", "name": "cadabra_it_28000_ssl"}, "Check that the database server is running"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := withName(cfg, cfg["name"])
			for k, v := range tt.override {
				c[k] = v
			}
			dir := t.TempDir()
			writeProject(t, dir, providerType, c, connectSchema)
			err := planError(t, dir)
			var ce *planner.ConnectError
			if !errors.As(err, &ce) {
				t.Fatalf("expected a ConnectError, got %T: %v", err, err)
			}
			msg := err.Error()
			if !strings.Contains(msg, tt.want) {
				t.Errorf("message lacks %q:\n%s", tt.want, msg)
			}
			if !strings.Contains(msg, `as user "`+c["user"]+`"`) {
				t.Errorf("message should name the user:\n%s", msg)
			}
			if strings.Contains(msg, "wrong-Pa55-xyz") {
				t.Errorf("message contains the password:\n%s", msg)
			}
		})
	}
}

func TestPostgres_ConnectErrors(t *testing.T) {
	testConnectErrors(t, "postgres", newPostgresDB(t))
}

func TestMySQL_ConnectErrors(t *testing.T) {
	testConnectErrors(t, "mysql", newMySQLDB(t))
}
