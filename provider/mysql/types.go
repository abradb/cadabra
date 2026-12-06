package mysql

import (
	"fmt"
	"strings"

	"github.com/abradb/cadabra/schema"
)

// genericToMySQL maps generic type names to MySQL type strings.
var genericToMySQL = map[string]string{
	"integer":     "INT",
	"int":         "INT",
	"bigint":      "BIGINT",
	"smallint":    "SMALLINT",
	"serial":      "INT",    // AUTO_INCREMENT handled separately
	"bigserial":   "BIGINT", // AUTO_INCREMENT handled separately
	"boolean":     "TINYINT(1)",
	"bool":        "TINYINT(1)",
	"text":        "TEXT",
	"varchar":     "VARCHAR",
	"char":        "CHAR",
	"numeric":     "DECIMAL",
	"decimal":     "DECIMAL",
	"float":       "FLOAT",
	"double":      "DOUBLE",
	"timestamp":   "TIMESTAMP",
	"timestamptz": "TIMESTAMP", // MySQL TIMESTAMP is always UTC
	"date":        "DATE",
	"time":        "TIME",
	"uuid":        "CHAR(36)",
	"json":        "JSON",
	"jsonb":       "JSON", // MySQL has no binary JSON distinction
	"bytea":       "BLOB",
	"blob":        "BLOB",
}

// mysqlToGeneric maps MySQL data_type values to generic types.
var mysqlToGeneric = map[string]string{
	"int":       "integer",
	"bigint":    "bigint",
	"smallint":  "smallint",
	"tinyint":   "boolean",
	"text":      "text",
	"varchar":   "varchar",
	"char":      "char",
	"decimal":   "numeric",
	"float":     "float",
	"double":    "double",
	"timestamp": "timestamp",
	"datetime":  "timestamp",
	"date":      "date",
	"time":      "time",
	"json":      "json",
	"blob":      "blob",
}

// IsAutoIncrement returns true if the generic type implies AUTO_INCREMENT in MySQL.
func IsAutoIncrement(generic string) bool {
	lower := strings.ToLower(generic)
	return lower == "serial" || lower == "bigserial"
}

// MapType converts a generic ColumnType to a MySQL SQL type string.
func MapType(ct schema.ColumnType) (string, error) {
	if ct.Native != nil {
		return *ct.Native, nil
	}

	myType, ok := genericToMySQL[strings.ToLower(ct.Generic)]
	if !ok {
		return "", fmt.Errorf("unsupported type for MySQL: %q", ct.Generic)
	}

	if len(ct.Parameters) > 0 {
		if err := schema.ValidateTypeParameters(ct.Parameters); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s(%s)", myType, strings.Join(ct.Parameters, ", ")), nil
	}

	return myType, nil
}

// ReverseMapType converts a MySQL data type to a generic ColumnType.
func ReverseMapType(dataType string, charMaxLen *int64, numPrecision *int64, numScale *int64) schema.ColumnType {
	lower := strings.ToLower(dataType)

	generic, ok := mysqlToGeneric[lower]
	if !ok {
		native := dataType
		return schema.ColumnType{Native: &native}
	}

	ct := schema.ColumnType{Generic: generic}

	switch generic {
	case "varchar", "char":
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
