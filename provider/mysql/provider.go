package mysql

import (
	"database/sql"
	"fmt"
	"net"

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
}

func (p *MySQLProvider) Name() string {
	return "mysql"
}

func (p *MySQLProvider) Connect(config map[string]string) error {
	p.config = config
	p.database = config["name"]

	connector, err := mysql.NewConnector(buildConfig(config))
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

// buildConfig builds the driver configuration from the db block settings. It is passed
// to the driver as a struct rather than a DSN string, so reserved characters in the
// user, password or database name can't be read as part of another field.
func buildConfig(config map[string]string) *mysql.Config {
	cfg := mysql.NewConfig()
	cfg.User = getOrDefault(config, "user", "root")
	cfg.Passwd = config["password"]
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(getOrDefault(config, "host", "localhost"), getOrDefault(config, "port", "3306"))
	cfg.DBName = config["name"]
	cfg.ParseTime = true
	return cfg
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
	// connected database "public" so introspected tables line up with declared ones.
	database, label := p.database, "public"
	if len(schemaNames) > 0 && schemaNames[0] != "" && schemaNames[0] != "public" && schemaNames[0] != p.database {
		database, label = schemaNames[0], schemaNames[0]
	}

	tables, err := p.introspectTables(p.db, database, label)
	if err != nil {
		return nil, err
	}
	result.Tables = tables

	return result, nil
}

func (p *MySQLProvider) MapType(ct schema.ColumnType) (string, error) {
	return MapType(ct)
}

func (p *MySQLProvider) ReverseMapType(sqlType string) schema.ColumnType {
	return ReverseMapType(sqlType, nil, nil, nil)
}

func (p *MySQLProvider) GenerateSQL(ops []schema.Operation) ([]string, error) {
	return GenerateSQL(ops)
}

func (p *MySQLProvider) Execute(statements []string) error {
	tx, err := p.db.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	for _, stmt := range statements {
		if _, err := tx.Exec(stmt); err != nil {
			return fmt.Errorf("failed to execute %q: %w", stmt, err)
		}
	}

	return tx.Commit()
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
			"enums":              true,
			"check_constraints":  true,
			"identity_columns":   false,
			"column_comments":    true,
			"views":              false,
			"materialized_views": false,
			"functions":          false,
			"procedures":         false,
			"triggers":           false,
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
