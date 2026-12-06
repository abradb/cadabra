package planner

import (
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
