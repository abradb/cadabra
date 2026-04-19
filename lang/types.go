package lang

import (
	"fmt"
	"strings"

	"github.com/abradb/cadabra/schema"
	"github.com/zclconf/go-cty/cty"
)

// validGenericTypes is the set of recognized generic type keywords.
var validGenericTypes = map[string]bool{
	"integer":     true,
	"int":         true,
	"bigint":      true,
	"smallint":    true,
	"serial":      true,
	"bigserial":   true,
	"boolean":     true,
	"bool":        true,
	"text":        true,
	"varchar":     true,
	"char":        true,
	"numeric":     true,
	"decimal":     true,
	"float":       true,
	"double":      true,
	"timestamp":   true,
	"timestamptz": true,
	"date":        true,
	"time":        true,
	"uuid":        true,
	"json":        true,
	"jsonb":       true,
	"bytea":       true,
	"blob":        true,
}

// parametricTypes are types that accept parameters like varchar(255).
var parametricTypes = map[string]bool{
	"varchar": true,
	"char":    true,
	"numeric": true,
	"decimal": true,
}

// ParseColumnType parses a raw type string into a ColumnType.
// Handles bare keywords ("serial"), parameterized forms ("varchar(255)"),
// and native types (prefixed with nativePrefix).
func ParseColumnType(raw string) (schema.ColumnType, error) {
	raw = strings.TrimSpace(raw)

	// Check for native type
	if strings.HasPrefix(raw, nativePrefix) {
		native := strings.TrimPrefix(raw, nativePrefix)
		return schema.ColumnType{Native: &native}, nil
	}

	// Check for enum reference: enum.type_name
	if strings.HasPrefix(raw, "enum.") {
		return schema.ColumnType{Generic: raw}, nil
	}

	// Check for parameterized type: name(params)
	if idx := strings.Index(raw, "("); idx != -1 {
		if !strings.HasSuffix(raw, ")") {
			return schema.ColumnType{}, fmt.Errorf("invalid type syntax: %q (missing closing parenthesis)", raw)
		}
		name := strings.ToLower(strings.TrimSpace(raw[:idx]))
		paramsStr := raw[idx+1 : len(raw)-1]
		params := parseParams(paramsStr)

		if !validGenericTypes[name] {
			return schema.ColumnType{}, fmt.Errorf("unknown type: %q", name)
		}

		return schema.ColumnType{
			Generic:    name,
			Parameters: params,
		}, nil
	}

	// Bare keyword
	lower := strings.ToLower(raw)
	if !validGenericTypes[lower] {
		return schema.ColumnType{}, fmt.Errorf("unknown type: %q", raw)
	}

	return schema.ColumnType{Generic: lower}, nil
}

// TypeKeywordVariables returns all generic type names as HCL variables.
// This allows bare keywords like `type = serial` to evaluate to the string "serial"
// in the HCL eval context, so gohcl can decode them as plain strings.
func TypeKeywordVariables() map[string]cty.Value {
	vars := make(map[string]cty.Value)
	for name := range validGenericTypes {
		vars[name] = cty.StringVal(name)
	}
	return vars
}

// IsValidType checks if a type name is a recognized generic type.
func IsValidType(name string) bool {
	return validGenericTypes[strings.ToLower(name)]
}

// RequiresParameters returns true if the type typically needs parameters.
func RequiresParameters(name string) bool {
	return parametricTypes[strings.ToLower(name)]
}

func parseParams(s string) []string {
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}
