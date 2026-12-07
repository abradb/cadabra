package schema

// LintConfig is the lint block of the schema files: the lint rules whose severity or
// options it changes. The lint package checks it and applies it.
type LintConfig struct {
	Rules []LintRuleConfig

	// Source is where the lint block is declared, e.g. "lint.cadabra:1", for messages.
	Source string
}

// LintRuleConfig is a rule block in the lint block.
type LintRuleConfig struct {
	Name string

	// Severity is "error", "warning" or "off", as declared; "" keeps the rule's default.
	Severity string

	// Options are the rule's other attributes, such as a naming rule's pattern, as
	// strings. Numbers are written as decimals.
	Options map[string]string

	// Source is where the rule block is declared, for messages.
	Source string
}

// LintIgnore is a lint_ignore block in a table, column, index, foreign key, check,
// view, function or procedure block: a lint rule not to report for that object (and,
// in a table, for anything in it), and why.
type LintIgnore struct {
	Rule   string
	Reason string
}
