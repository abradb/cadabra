package postgres

import (
	"fmt"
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

// posteresToGeneric maps PostgreSQL information_schema data_type values to generic types.
var postgresToGeneric = map[string]string{
	"integer":                     "integer",
	"bigint":                      "bigint",
	"smallint":                    "smallint",
	"boolean":                     "boolean",
	"text":                        "text",
	"character varying":           "varchar",
	"character":                   "char",
	"numeric":                     "numeric",
	"real":                        "float",
	"double precision":            "double",
	"timestamp without time zone": "timestamp",
	"timestamp with time zone":    "timestamptz",
	"date":                        "date",
	"time without time zone":      "time",
	"uuid":                        "uuid",
	"json":                        "json",
	"jsonb":                       "jsonb",
	"bytea":                       "bytea",
}

// MapType converts a generic ColumnType to a PostgreSQL SQL type string.
func MapType(ct schema.ColumnType) (string, error) {
	if ct.Native != nil {
		return *ct.Native, nil
	}

	// Handle enum references: enum.type_name -> just the type name
	if strings.HasPrefix(ct.Generic, "enum.") {
		enumName := strings.TrimPrefix(ct.Generic, "enum.")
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

// ReverseMapType converts a PostgreSQL data type to a generic ColumnType.
func ReverseMapType(dataType string, charMaxLen *int64, numPrecision *int64, numScale *int64, udtName string) schema.ColumnType {
	lower := strings.ToLower(dataType)

	// Check UDT name for types not exposed well via data_type
	if udtName != "" {
		switch strings.ToLower(udtName) {
		case "uuid":
			return schema.ColumnType{Generic: "uuid"}
		case "jsonb":
			return schema.ColumnType{Generic: "jsonb"}
		case "json":
			return schema.ColumnType{Generic: "json"}
		}
	}

	generic, ok := postgresToGeneric[lower]
	if !ok {
		// Unknown type. treat as native
		native := dataType
		return schema.ColumnType{Native: &native}
	}

	ct := schema.ColumnType{Generic: generic}

	// Add parameters for parameterized types
	switch generic {
	case "varchar":
		if charMaxLen != nil {
			ct.Parameters = []string{fmt.Sprintf("%d", *charMaxLen)}
		}
	case "char":
		if charMaxLen != nil {
			ct.Parameters = []string{fmt.Sprintf("%d", *charMaxLen)}
		}
	case "numeric":
		if numPrecision != nil {
			if numScale != nil && *numScale > 0 {
				ct.Parameters = []string{fmt.Sprintf("%d", *numPrecision), fmt.Sprintf("%d", *numScale)}
			} else {
				ct.Parameters = []string{fmt.Sprintf("%d", *numPrecision)}
			}
		}
	}

	return ct
}

// IsSerialType checks if a PostgreSQL default expression indicates a serial column.
func IsSerialType(defaultExpr string) bool {
	return strings.Contains(defaultExpr, "nextval(")
}
