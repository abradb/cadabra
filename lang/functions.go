package lang

import (
	"fmt"
	"os"

	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
)

// nativePrefix is used to mark a type as provider-specific native.
const nativePrefix = "__native__:"

// EnvFunc reads an environment variable. Returns an error if not set.
var EnvFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{
			Name: "name",
			Type: cty.String,
		},
	},
	Type: function.StaticReturnType(cty.String),
	Impl: func(args []cty.Value, retType cty.Type) (cty.Value, error) {
		name := args[0].AsString()
		val := os.Getenv(name)
		if val == "" {
			return cty.StringVal(""), fmt.Errorf("environment variable %q is not set", name)
		}
		return cty.StringVal(val), nil
	},
})

// NativeFunc marks a type as provider-specific native.
// Returns a prefixed string that the parser recognizes.
var NativeFunc = function.New(&function.Spec{
	Params: []function.Parameter{
		{
			Name: "type_string",
			Type: cty.String,
		},
	},
	Type: function.StaticReturnType(cty.String),
	Impl: func(args []cty.Value, retType cty.Type) (cty.Value, error) {
		typeStr := args[0].AsString()
		return cty.StringVal(nativePrefix + typeStr), nil
	},
})

// NowFunc represents a database "now" default value.
var NowFunc = function.New(&function.Spec{
	Params: []function.Parameter{},
	Type:   function.StaticReturnType(cty.String),
	Impl: func(args []cty.Value, retType cty.Type) (cty.Value, error) {
		return cty.StringVal("now()"), nil
	},
})

// Functions returns the map of custom HCL functions available in .cadabra files.
func Functions() map[string]function.Function {
	return map[string]function.Function{
		"env":    EnvFunc,
		"native": NativeFunc,
		"now":    NowFunc,
	}
}
