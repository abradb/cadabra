package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"

	"github.com/jackc/pgx/v5"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

func init() {
	provider.Register("postgres", func() provider.Provider {
		return &PostgresProvider{}
	})
}

// PostgresProvider implements the Provider interface for PostgreSQL.
type PostgresProvider struct {
	conn   *pgx.Conn
	config map[string]string

	viewSchemas map[string]bool // see ReadViewsIn; nil reads all

	// routineSchemas and triggerSchemas limit the functions and triggers Introspect
	// reads (see ReadRoutinesIn); nil reads all.
	routineSchemas, triggerSchemas map[string]bool
}

func (p *PostgresProvider) Name() string {
	return "postgres"
}

func (p *PostgresProvider) Connect(config map[string]string) error {
	p.config = config

	conn, err := pgx.Connect(context.Background(), BuildDSN(config))
	if err != nil {
		return fmt.Errorf("failed to connect to PostgreSQL: %w", err)
	}

	p.conn = conn
	return nil
}

// BuildDSN builds a postgres:// connection URL from the db block settings. Each part is
// escaped, so reserved characters in the user, password or database name stay part of
// that value. The URL contains the password, so never print it.
func BuildDSN(config map[string]string) string {
	host := getOrDefault(config, "host", "localhost")
	port := getOrDefault(config, "port", "5432")
	user := getOrDefault(config, "user", "postgres")
	password, hasPassword := config["password"]
	params := url.Values{"sslmode": {getOrDefault(config, "sslmode", "prefer")}}
	// TLS files: sslrootcert is the CA used by verify-ca/verify-full (without it, the
	// system's trusted CAs are used); sslcert/sslkey are a client certificate.
	for _, key := range []string{"sslrootcert", "sslcert", "sslkey"} {
		if v := config[key]; v != "" {
			params.Set(key, v)
		}
	}

	u := &url.URL{
		Scheme:   "postgres",
		Host:     net.JoinHostPort(host, port),
		Path:     "/" + config["name"],
		RawQuery: params.Encode(),
	}
	if hasPassword {
		u.User = url.UserPassword(user, password)
	} else {
		u.User = url.User(user)
	}
	return u.String()
}

func (p *PostgresProvider) Close() error {
	if p.conn != nil {
		return p.conn.Close(context.Background())
	}
	return nil
}

func (p *PostgresProvider) MapType(ct schema.ColumnType) (string, error) {
	return MapType(ct)
}

func (p *PostgresProvider) ReverseMapType(sqlType string) schema.ColumnType {
	return ReverseMapType(sqlType)
}

func (p *PostgresProvider) GenerateSQL(ops []schema.Operation) ([]string, error) {
	return GenerateSQL(ops)
}

// Execute runs the statements in one transaction. Enum values that GenerateSQL adds
// (its leading ALTER TYPE ... ADD VALUE statements) are committed first, in a
// transaction of their own, when other statements follow: PostgreSQL can't use a new
// enum value in the transaction that adds it.
func (p *PostgresProvider) Execute(statements []string, progress func(i int)) error {
	n := 0
	for n < len(statements) && IsAddEnumValue(statements[n]) {
		n++
	}
	if n == 0 || n == len(statements) {
		return p.execTx(statements, 0, progress)
	}
	if err := p.execTx(statements[:n], 0, progress); err != nil {
		return err
	}
	if err := p.execTx(statements[n:], n, progress); err != nil {
		var execErr *provider.ExecError
		if errors.As(err, &execErr) {
			execErr.Committed = n
			return execErr
		}
		return &provider.ExecError{Index: -1, Committed: n, Err: err}
	}
	return nil
}

// execTx runs statements in one transaction. offset is the position of the first one
// in the statements passed to Execute.
func (p *PostgresProvider) execTx(statements []string, offset int, progress func(i int)) error {
	ctx := context.Background()

	tx, err := p.conn.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)

	// Run each statement with the extended query protocol. Unlike pgx's Exec without
	// arguments (simple protocol), it rejects a string holding more than one statement,
	// so every generated statement runs as exactly one statement.
	pgConn := tx.Conn().PgConn()
	for i, stmt := range statements {
		if progress != nil {
			progress(offset + i)
		}
		if err := pgConn.ExecParams(ctx, stmt, nil, nil, nil, nil).Read().Err; err != nil {
			return &provider.ExecError{Index: offset + i, Statement: stmt, Err: err}
		}
	}

	return tx.Commit(ctx)
}

func (p *PostgresProvider) MapDefault(defaultVal string, colType schema.ColumnType) string {
	switch defaultVal {
	case "now()":
		return "NOW()"
	default:
		return defaultVal
	}
}

func (p *PostgresProvider) Metadata() provider.DBMetadata {
	return provider.DBMetadata{
		Name:    "postgres",
		Version: "0.1.0",
		Source:  "built-in",
		Capabilities: map[string]bool{
			"introspect":         true,
			"migrate":            true,
			"transactional_ddl":  true,
			"enums":              true,
			"check_constraints":  true,
			"identity_columns":   true,
			"column_comments":    true,
			"views":              true,
			"materialized_views": true,
			"functions":          true,
			"procedures":         false,
			"triggers":           false,
			"sequences":          true,
			"extensions":         true,
		},
		Types: []string{
			"integer", "bigint", "smallint", "serial", "bigserial",
			"text", "varchar", "char", "boolean",
			"float", "double", "numeric",
			"timestamp", "timestamptz", "date", "time",
			"uuid", "json", "jsonb", "bytea",
		},
	}
}

func getOrDefault(config map[string]string, key, defaultVal string) string {
	if v, ok := config[key]; ok && v != "" {
		return v
	}
	return defaultVal
}
