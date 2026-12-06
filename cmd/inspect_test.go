package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/abradb/cadabra/lang"
	"github.com/abradb/cadabra/schema"
)

func TestWriteInspected_NeverWritesPassword(t *testing.T) {
	const password = "s3cr3t@p:ss/w?rd"
	providerType, config, err := parseConnectionURL("postgres://app:s3cr3t%40p%3Ass%2Fw%3Frd@db.internal:5433/mydb?sslmode=require&sslpassword=keypass")
	if err != nil {
		t.Fatal(err)
	}
	if config["password"] != password {
		t.Fatalf("parsed password = %q", config["password"])
	}

	s := &schema.Schema{Tables: []*schema.Table{{
		Name:       "users",
		SchemaName: "public",
		Columns:    []*schema.Column{{Name: "id", Type: schema.ColumnType{Generic: "integer"}}},
	}}}
	var out, errOut bytes.Buffer
	if err := writeInspected(&out, &errOut, providerType, config, s); err != nil {
		t.Fatal(err)
	}

	got := out.String()
	for _, secret := range []string{password, "s3cr3t", "keypass"} {
		if strings.Contains(got, secret) || strings.Contains(errOut.String(), secret) {
			t.Errorf("output contains secret %q:\n%s\n%s", secret, got, errOut.String())
		}
	}
	wantDB := `db "postgres" {
  host     = "db.internal"
  port     = "5433"
  user     = "app"
  password = env("DB_PASSWORD")
  name     = "mydb"
  sslmode  = "require"
}
`
	if !strings.HasPrefix(got, wantDB) {
		t.Errorf("db block:\n%s\nwant prefix:\n%s", got, wantDB)
	}
	if !strings.Contains(errOut.String(), "DB_PASSWORD") {
		t.Errorf("expected a DB_PASSWORD hint on stderr, got %q", errOut.String())
	}

	// The output parses back and picks up the password from the environment.
	t.Setenv("DB_PASSWORD", password)
	parsed, err := lang.ParseBytes(out.Bytes(), "main.cadabra")
	if err != nil {
		t.Fatalf("parse: %v\n%s", err, got)
	}
	if parsed.Database.Config["password"] != password {
		t.Errorf("password from env = %q", parsed.Database.Config["password"])
	}
}

func TestWriteInspected_NoPassword(t *testing.T) {
	providerType, config, err := parseConnectionURL("mysql://root@localhost:3306/mydb")
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if err := writeInspected(&out, &errOut, providerType, config, &schema.Schema{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "password") {
		t.Errorf("unexpected password key:\n%s", out.String())
	}
	if errOut.Len() != 0 {
		t.Errorf("unexpected hint: %q", errOut.String())
	}
}

func TestParseConnectionURL_ErrorOmitsPassword(t *testing.T) {
	_, _, err := parseConnectionURL("postgres://app:hunter2@db.internal:notaport/mydb")
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "hunter2") {
		t.Errorf("error leaks the password: %v", err)
	}
}
