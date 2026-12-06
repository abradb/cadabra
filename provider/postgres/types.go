package postgres

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// genericToPostgres maps generic type names to PostgreSQL type strings.
var genericToPostgres = map[string]string{
	"integer":     "INTEGER",
	"int":         "INTEGER",
	"bigint":      "BIGINT",
	"smallint":    "SMALLINT",
	"serial":      "SERIAL",
	"bigserial":   "BIGSERIAL",
	"boolean":     "BOOLEAN",
	"bool":        "BOOLEAN",
	"text":        "TEXT",
	"varchar":     "VARCHAR",
	"char":        "CHAR",
	"numeric":     "NUMERIC",
	"decimal":     "NUMERIC",
	"float":       "REAL",
	"double":      "DOUBLE PRECISION",
	"timestamp":   "TIMESTAMP",
	"timestamptz": "TIMESTAMPTZ",
	"date":        "DATE",
	"time":        "TIME",
	"uuid":        "UUID",
	"json":        "JSON",
	"jsonb":       "JSONB",
	"bytea":       "BYTEA",
	"blob":        "BYTEA",
}

// formatTypeRe splits format_type() output such as "character varying(255)",
// "numeric(10,2)" or "timestamp(3) with time zone" into name, parameters and time zone.
var formatTypeRe = regexp.MustCompile(`^([a-z][a-z ]*?)(?:\((\d+)(?:,(\d+))?\))?( with time zone| without time zone)?$`)

// plainGeneric maps format_type() names without parameters to generic types.
var plainGeneric = map[string]string{
	"integer":          "integer",
	"bigint":           "bigint",
	"smallint":         "smallint",
	"boolean":          "boolean",
	"text":             "text",
	"real":             "float",
	"double precision": "double",
	"date":             "date",
	"uuid":             "uuid",
	"json":             "json",
	"jsonb":            "jsonb",
	"bytea":            "bytea",
}

// MapType converts a generic ColumnType to a PostgreSQL SQL type string.
func MapType(ct schema.ColumnType) (string, error) {
	if ct.Native != nil {
		return *ct.Native, nil
	}

	// An enum reference is the enum's type, qualified with its schema unless that is
	// public, so it doesn't depend on the search_path.
	if enumName, ok := ct.EnumName(); ok {
		if ct.EnumSchema != "" && ct.EnumSchema != "public" {
			return quoteIdent(ct.EnumSchema) + "." + quoteIdent(enumName), nil
		}
		return quoteIdent(enumName), nil
	}

	pgType, ok := genericToPostgres[strings.ToLower(ct.Generic)]
	if !ok {
		return "", fmt.Errorf("unsupported type for PostgreSQL: %q", ct.Generic)
	}

	if len(ct.Parameters) > 0 {
		if err := schema.ValidateTypeParameters(ct.Parameters); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s(%s)", pgType, strings.Join(ct.Parameters, ", ")), nil
	}

	return pgType, nil
}

// ReverseMapType converts a type as written by PostgreSQL's format_type() to a
// ColumnType. Types with a generic equivalent come back generic; anything else (arrays,
// interval, inet, extension types, ...) comes back as a native type, verbatim.
func ReverseMapType(formatted string) schema.ColumnType {
	native := func() schema.ColumnType {
		n := formatted
		return schema.ColumnType{Native: &n}
	}
	m := formatTypeRe.FindStringSubmatch(formatted)
	if m == nil {
		return native()
	}
	name, params, zone := m[1], []string{}, m[4]
	for _, p := range m[2:4] {
		if p != "" {
			params = append(params, p)
		}
	}
	if len(params) == 0 {
		params = nil
	}

	var generic string
	switch {
	case zone == "" && plainGeneric[name] != "" && params == nil:
		generic = plainGeneric[name]
	case zone == "" && name == "character varying" && len(params) <= 1:
		generic = "varchar"
	case zone == "" && name == "character" && len(params) <= 1:
		generic = "char"
	case zone == "" && name == "numeric":
		generic = "numeric"
	case name == "timestamp" && zone == " without time zone" && len(params) <= 1:
		generic = "timestamp"
	case name == "timestamp" && zone == " with time zone" && len(params) <= 1:
		generic = "timestamptz"
	case name == "time" && zone == " without time zone" && len(params) <= 1:
		generic = "time"
	default:
		return native()
	}
	return schema.ColumnType{Generic: generic, Parameters: params}
}

// IsSerialType checks if a PostgreSQL default expression indicates a serial column.
func IsSerialType(defaultExpr string) bool {
	return strings.Contains(defaultExpr, "nextval(")
}
