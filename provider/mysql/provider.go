package mysql

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"github.com/go-sql-driver/mysql"

	"github.com/abradb/cadabra/provider"
	"github.com/abradb/cadabra/schema"
)

func init() {
	provider.Register("mysql", func() provider.Provider {
		return &MySQLProvider{}
	})
}

// MySQLProvider implements the Provider interface for MySQL.
type MySQLProvider struct {
	db       *sql.DB
	config   map[string]string
	database string
	reserved map[string]bool // reserved words, read by Introspect

	// noBackslashEscapes is set by Introspect when the connection's sql_mode has
	// NO_BACKSLASH_ESCAPES: the string literals of the expressions and defaults it reads
	// are then written as the connection reads them, with a backslash as a backslash.
	noBackslashEscapes bool

	viewSchemas map[string]bool // see ReadViewsIn; nil reads all

	// routineSchemas and triggerSchemas limit the functions and triggers Introspect
	// reads (see ReadRoutinesIn); nil reads all.
	routineSchemas, triggerSchemas map[string]bool
}

// ReadViewsIn limits the views Introspect reads to those of the given schemas ("public"
// for the db block's database); nil, the default, reads the views of every schema it
// reads. plan reads only the schemas where the files declare views.
func (p *MySQLProvider) ReadViewsIn(schemas []string) {
	if schemas == nil {
		p.viewSchemas = nil
		return
	}
	p.viewSchemas = map[string]bool{}
	for _, s := range schemas {
		if s == p.database {
			s = "public"
		}
		p.viewSchemas[s] = true
	}
}

func (p *MySQLProvider) Name() string {
	return "mysql"
}

func (p *MySQLProvider) Connect(config map[string]string) error {
	p.config = config
	p.database = config["name"]

	cfg, err := BuildConfig(config)
	if err != nil {
		return fmt.Errorf("invalid MySQL connection settings: %w", err)
	}
	connector, err := mysql.NewConnector(cfg)
	if err != nil {
		return fmt.Errorf("failed to connect to MySQL: %w", err)
	}
	db := sql.OpenDB(connector)

	if err := db.Ping(); err != nil {
		return fmt.Errorf("failed to ping MySQL: %w", err)
	}

	p.db = db
	return nil
}

// BuildConfig builds the go-sql-driver/mysql configuration from the db block settings. It is passed
// to the driver as a struct rather than a DSN string, so reserved characters in the
// user, password or database name can't be read as part of another field.
func BuildConfig(config map[string]string) (*mysql.Config, error) {
	host := getOrDefault(config, "host", "localhost")
	cfg := mysql.NewConfig()
	cfg.User = getOrDefault(config, "user", "root")
	cfg.Passwd = config["password"]
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(host, getOrDefault(config, "port", "3306"))
	cfg.DBName = config["name"]
	cfg.ParseTime = true

	// sslmode uses the same values as PostgreSQL so a db block reads the same for both.
	switch mode := getOrDefault(config, "sslmode", "prefer"); mode {
	case "disable":
		cfg.TLSConfig = "false"
	case "prefer":
		// TLS when the server supports it, like the mysql client's default. As with
		// PostgreSQL's prefer, the server certificate is not verified.
		cfg.TLSConfig = "preferred"
		cfg.AllowFallbackToPlaintext = true
	case "require", "verify-ca", "verify-full":
		tlsConfig, err := tlsConfigFor(mode, host, config)
		if err != nil {
			return nil, err
		}
		cfg.TLS = tlsConfig
	default:
		return nil, fmt.Errorf("unsupported sslmode %q (use disable, prefer, require, verify-ca or verify-full)", mode)
	}

	return cfg, nil
}

// tlsConfigFor returns the TLS settings for the require, verify-ca and verify-full modes.
// CA and client certificate files come from sslrootcert, sslcert and sslkey; without
// sslrootcert the system's trusted CAs are used.
func tlsConfigFor(mode, host string, config map[string]string) (*tls.Config, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}

	if path := config["sslrootcert"]; path != "" {
		pem, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading sslrootcert: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("sslrootcert %s contains no PEM certificates", path)
		}
		tlsConfig.RootCAs = pool
	}

	certFile, keyFile := config["sslcert"], config["sslkey"]
	if (certFile == "") != (keyFile == "") {
		return nil, errors.New("sslcert and sslkey must be set together")
	}
	if certFile != "" {
		cert, err := tls.LoadX509KeyPair(certFile, keyFile)
		if err != nil {
			return nil, fmt.Errorf("loading sslcert/sslkey: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	switch mode {
	case "require":
		// Encrypt only, matching PostgreSQL's require.
		tlsConfig.InsecureSkipVerify = true
	case "verify-ca":
		// Check that a trusted CA signed the certificate, but not the hostname.
		tlsConfig.InsecureSkipVerify = true
		roots := tlsConfig.RootCAs
		tlsConfig.VerifyConnection = func(state tls.ConnectionState) error {
			if len(state.PeerCertificates) == 0 {
				return errors.New("server sent no certificate")
			}
			intermediates := x509.NewCertPool()
			for _, cert := range state.PeerCertificates[1:] {
				intermediates.AddCert(cert)
			}
			_, err := state.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates})
			return err
		}
	case "verify-full":
		tlsConfig.ServerName = host
	}

	return tlsConfig, nil
}

func (p *MySQLProvider) Close() error {
	if p.db != nil {
		return p.db.Close()
	}
	return nil
}

func (p *MySQLProvider) Introspect(schemaNames []string) (*schema.Schema, error) {
	result := &schema.Schema{
		Database: schema.DatabaseConfig{Type: "mysql"},
	}

	// In MySQL, "schema" is the database itself. Tables declared without a schema get
	// the default "public", which here means the database from the db block. Label the
	// connected database "public" so introspected tables line up with declared ones; any
	// other schema name is another database on the same server.
	if len(schemaNames) == 0 {
		schemaNames = []string{"public"}
	}
	p.reserved = reservedWords(p.db)
	// Declared expressions are read as this connection reads them: whether double
	// quotes are strings or names, and whether a backslash escapes.
	var sqlMode string
	if err := p.db.QueryRow(`SELECT @@SESSION.sql_mode`).Scan(&sqlMode); err == nil {
		result.SQLMode = sqlMode
	}
	var user string
	if err := p.db.QueryRow(`SELECT CURRENT_USER()`).Scan(&user); err == nil {
		result.User = user
	}
	p.noBackslashEscapes = schema.HasSQLMode(sqlMode, "NO_BACKSLASH_ESCAPES")
	// With binary logging on, MySQL refuses functions that may change data in ways a
	// replica can't repeat, unless log_bin_trust_function_creators is set.
	var logBin, trustCreators int
	if err := p.db.QueryRow(`SELECT @@GLOBAL.log_bin, @@GLOBAL.log_bin_trust_function_creators`).Scan(&logBin, &trustCreators); err == nil {
		result.UnsafeFunctionsRefused = logBin == 1 && trustCreators == 0
	}
	seen := map[string]bool{}
	for _, name := range schemaNames {
		database, label := p.database, "public"
		if name != "" && name != "public" && name != p.database {
			database, label = name, name
		}
		if seen[database] {
			continue
		}
		seen[database] = true
		var found string
		switch err := p.db.QueryRow(`SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME = ?`,
			database).Scan(&found); {
		case err == nil:
			result.Schemas = append(result.Schemas, label)
		case !errors.Is(err, sql.ErrNoRows):
			return nil, fmt.Errorf("checking whether database %q exists: %w", database, err)
		}
		tables, err := p.introspectTables(p.db, database, label, &result.Warnings)
		if err != nil {
			return nil, err
		}
		result.Tables = append(result.Tables, tables...)
		if p.routineSchemas == nil || p.routineSchemas[label] {
			if err := p.introspectRoutines(p.db, database, label, result); err != nil {
				return nil, fmt.Errorf("routines of %s: %w", database, err)
			}
		}
		if p.triggerSchemas == nil || p.triggerSchemas[label] {
			if err := p.introspectTriggers(p.db, database, label, result); err != nil {
				return nil, fmt.Errorf("triggers of %s: %w", database, err)
			}
		}
		if p.viewSchemas == nil || p.viewSchemas[label] {
			views, err := p.introspectViews(p.db, database, label, &result.Warnings)
			if err != nil {
				return nil, fmt.Errorf("views of %s: %w", database, err)
			}
			result.Views = append(result.Views, views...)
		}
	}

	return result, nil
}

func (p *MySQLProvider) MapType(ct schema.ColumnType) (string, error) {
	return MapType(ct)
}

func (p *MySQLProvider) ReverseMapType(sqlType string) schema.ColumnType {
	return ReverseMapType(sqlType)
}

func (p *MySQLProvider) NormalizeSchema(s *schema.Schema) {
	NormalizeSchema(s)
}

func (p *MySQLProvider) RewriteForInspect(s *schema.Schema) {
	LiftEnums(s)
}

func (p *MySQLProvider) GenerateSQL(ops []schema.Operation) ([]string, error) {
	return GenerateSQL(ops)
}

// Execute runs the statements one at a time. MySQL commits every DDL statement as it
// runs, so a transaction could not roll back the earlier ones when a later one fails;
// the caller reports which statements ran instead (see provider.ExecError).
func (p *MySQLProvider) Execute(statements []string, progress func(i int)) error {
	ctx := context.Background()
	conn, err := p.db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("failed to get a MySQL connection: %w", err)
	}
	defer conn.Close()

	for i, stmt := range statements {
		if progress != nil {
			progress(i)
		}
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return &provider.ExecError{Index: i, Statement: stmt, Err: definerHint(stmt, err), Committed: i,
				MaybeApplied: isConnectionError(err)}
		}
	}
	return nil
}

func (p *MySQLProvider) MapDefault(defaultVal string, colType schema.ColumnType) string {
	switch defaultVal {
	case "now()":
		return "CURRENT_TIMESTAMP"
	default:
		return defaultVal
	}
}

func (p *MySQLProvider) Metadata() provider.DBMetadata {
	return provider.DBMetadata{
		Name:    "mysql",
		Version: "0.1.0",
		Source:  "built-in",
		Capabilities: map[string]bool{
			"introspect":         true,
			"migrate":            true,
			"transactional_ddl":  false,
			"enums":              true,
			"check_constraints":  true,
			"identity_columns":   false,
			"column_comments":    true,
			"views":              true,
			"materialized_views": false,
			"functions":          true,
			"procedures":         true,
			"triggers":           true,
			"sequences":          false,
			"extensions":         false,
		},
		Types: []string{
			"integer", "bigint", "smallint", "serial", "bigserial",
			"text", "varchar", "char", "boolean",
			"float", "double", "numeric",
			"timestamp", "date", "time",
			"json", "blob",
		},
	}
}

func getOrDefault(config map[string]string, key, defaultVal string) string {
	if v, ok := config[key]; ok && v != "" {
		return v
	}
	return defaultVal
}

// definerHint explains MySQL refusing a statement that keeps a view's, routine's or
// trigger's definer, another account than the one cadabra connects as, and refusing a
// function because of binary logging.
func definerHint(stmt string, err error) error {
	var mysqlErr *mysql.MySQLError
	if !errors.As(err, &mysqlErr) {
		return err
	}
	switch {
	case mysqlErr.Number == 1227 && strings.Contains(stmt, " DEFINER = "):
		return fmt.Errorf("%w. cadabra keeps the definer of a view, routine or trigger when it replaces it, and making "+
			"another account the definer needs the SET_ANY_DEFINER privilege (SET_USER_ID before MySQL 8.2, or SUPER). "+
			"Grant it to the user cadabra connects as, or change the definer yourself: cadabra doesn't make its own user "+
			"the definer, which would change whose privileges it uses", err)
	case mysqlErr.Number == 1418:
		return fmt.Errorf("%w. With binary logging on, MySQL creates a function only if it declares deterministic = true, "+
			"or data_access = \"no sql\" or \"reads sql data\", unless the server sets log_bin_trust_function_creators. "+
			"Declare what the function does, if that is true of it, or ask the server's administrator", err)
	case mysqlErr.Number == 1419:
		return fmt.Errorf("%w. With binary logging on, creating a function or trigger needs the SUPER privilege, unless "+
			"the server sets log_bin_trust_function_creators. Ask the server's administrator for either", err)
	}
	return err
}

// isConnectionError reports whether err means the connection to the server was lost,
// rather than the server rejecting the statement.
func isConnectionError(err error) bool {
	var netErr net.Error
	var mysqlErr *mysql.MySQLError
	switch {
	case errors.As(err, &mysqlErr):
		return false
	case errors.Is(err, driver.ErrBadConn), errors.Is(err, mysql.ErrInvalidConn),
		errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.As(err, &netErr):
		return true
	}
	return false
}
