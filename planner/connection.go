package planner

import (
	"fmt"
	"net"
	"regexp"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// connectionDefaults are the settings each database uses when the db block leaves them
// out, as the providers apply them.
var connectionDefaults = map[string]map[string]string{
	"postgres": {"host": "localhost", "port": "5432", "user": "postgres", "sslmode": "prefer"},
	"mysql":    {"host": "localhost", "port": "3306", "user": "root", "sslmode": "prefer"},
}

// ConnectionSummary describes the database a db block connects to, for messages:
// database, host, port, user and sslmode. It never includes the password.
func ConnectionSummary(db schema.DatabaseConfig) string {
	get := func(key string) string {
		if v := db.Config[key]; v != "" {
			return v
		}
		return connectionDefaults[db.Type][key]
	}
	s := fmt.Sprintf("%s database %q on %s as user %q (sslmode %s",
		db.Type, db.Config["name"], net.JoinHostPort(get("host"), get("port")), get("user"), get("sslmode"))
	if root := db.Config["sslrootcert"]; root != "" {
		s += ", sslrootcert " + root
	}
	return s + ")"
}

// ConnectError is returned when the database in the db block can't be reached. Its
// message says what was tried, without the password, and what to check.
type ConnectError struct {
	Target string // ConnectionSummary of the db block
	Hint   string // what to check
	Extra  string // further advice, e.g. about the state file
	Err    error
}

// NewConnectError explains err, a failure to connect to db.
func NewConnectError(db schema.DatabaseConfig, err error) *ConnectError {
	return &ConnectError{Target: ConnectionSummary(db), Hint: connectHint(db, err), Err: err}
}

func (e *ConnectError) Error() string {
	msg := fmt.Sprintf("could not connect to %s:\n  %v\n%s", e.Target, e.Err, e.Hint)
	if e.Extra != "" {
		msg += "\n" + e.Extra
	}
	return msg
}

func (e *ConnectError) Unwrap() error { return e.Err }

// quotedSettingsRe matches the connection settings pgx repeats in its errors, in
// backticks: `host=localhost user=app database=app`.
var quotedSettingsRe = regexp.MustCompile("`[^`]*`")

// connectHint says what to check for a failed connection, from the error's wording:
// the drivers report the same failures differently and in wrapped errors. The settings
// pgx repeats in the message are left out, so that a database, user or host name such
// as app_28000 or ssl_admin can't pass for an error code or a TLS failure.
func connectHint(db schema.DatabaseConfig, err error) string {
	msg := strings.ToLower(quotedSettingsRe.ReplaceAllString(err.Error(), "``"))
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(msg, w) {
				return true
			}
		}
		return false
	}
	switch {
	// MySQL's 1044 also says access denied for user, but the password was accepted.
	case has("error 1044"):
		return fmt.Sprintf("The user may not use the database %q. Grant it access, or fix user and name in the db block.", db.Config["name"])
	case has("sqlstate 28p01", "sqlstate 28000", "error 1045", "password authentication failed", "access denied for user"):
		hint := "Check user and password in the db block."
		if db.Config["password"] == "" {
			hint += " The db block sets no password: add password = env(\"DB_PASSWORD\") and set DB_PASSWORD."
		}
		return hint
	case has("sqlstate 3d000", "error 1049", "unknown database") || (has("database") && has("does not exist")):
		return fmt.Sprintf("The database %q doesn't exist on the server. Create it first, or fix name in the db block.", db.Config["name"])
	case has("x509", "certificate", "tls", "ssl"):
		return "Check sslmode and sslrootcert in the db block: the server's certificate must be signed by the CA in " +
			"sslrootcert (or a system CA), and verify-full also checks that it names host."
	case has("no such host", "server misbehaving"):
		return "The host name can't be resolved. Check host in the db block."
	case has("connection refused", "timeout", "timed out", "no route to host", "network is unreachable", "dial"):
		return "Check that the database server is running and reachable, and that host and port in the db block are right."
	}
	return "Check that the database server is running, and the host, port, user, password and name in the db block."
}
