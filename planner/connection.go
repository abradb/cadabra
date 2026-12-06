package planner

import (
	"fmt"
	"net"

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
