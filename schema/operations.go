package schema

import (
	"fmt"
	"strings"
)

// OperationType represents the kind of migration operation.
type OperationType int

const (
	OpCreateTable OperationType = iota
	OpDropTable
	OpAddColumn
	OpDropColumn
	OpAlterColumn
	OpAddIndex
	OpDropIndex
	OpAddForeignKey
	OpDropForeignKey
	OpAddCheck
	OpDropCheck
	OpCreateEnum
	OpDropEnum
	OpAlterEnum
	OpAddPrimaryKey
	OpDropPrimaryKey
	OpCreateSchema
	OpAlterTable
	OpCreateView
	OpDropView
	OpReplaceView
	OpCreateSequence
	OpDropSequence
	OpAlterSequence
	OpCreateExtension
	OpDropExtension
	OpAlterExtension
	OpCreateFunction
	OpDropFunction
	OpReplaceFunction
	OpCreateTrigger
	OpDropTrigger
	OpReplaceTrigger
)

// String returns a human-readable name for the operation type.
func (ot OperationType) String() string {
	switch ot {
	case OpCreateTable:
		return "CreateTable"
	case OpDropTable:
		return "DropTable"
	case OpAddColumn:
		return "AddColumn"
	case OpDropColumn:
		return "DropColumn"
	case OpAlterColumn:
		return "AlterColumn"
	case OpAddIndex:
		return "AddIndex"
	case OpDropIndex:
		return "DropIndex"
	case OpAddForeignKey:
		return "AddForeignKey"
	case OpDropForeignKey:
		return "DropForeignKey"
	case OpAddCheck:
		return "AddCheck"
	case OpDropCheck:
		return "DropCheck"
	case OpCreateEnum:
		return "CreateEnum"
	case OpDropEnum:
		return "DropEnum"
	case OpAlterEnum:
		return "AlterEnum"
	case OpAddPrimaryKey:
		return "AddPrimaryKey"
	case OpDropPrimaryKey:
		return "DropPrimaryKey"
	case OpCreateSchema:
		return "CreateSchema"
	case OpAlterTable:
		return "AlterTable"
	case OpCreateView:
		return "CreateView"
	case OpDropView:
		return "DropView"
	case OpReplaceView:
		return "ReplaceView"
	case OpCreateSequence:
		return "CreateSequence"
	case OpDropSequence:
		return "DropSequence"
	case OpAlterSequence:
		return "AlterSequence"
	case OpCreateExtension:
		return "CreateExtension"
	case OpDropExtension:
		return "DropExtension"
	case OpAlterExtension:
		return "AlterExtension"
	case OpCreateFunction:
		return "CreateFunction"
	case OpDropFunction:
		return "DropFunction"
	case OpReplaceFunction:
		return "ReplaceFunction"
	case OpCreateTrigger:
		return "CreateTrigger"
	case OpDropTrigger:
		return "DropTrigger"
	case OpReplaceTrigger:
		return "ReplaceTrigger"
	default:
		return "Unknown"
	}
}

// Operation represents a single migration action.
type Operation struct {
	Type       OperationType
	Table      string  // table name this operation applies to
	SchemaName string  // database schema name (e.g. "public")
	Column     *Column // for AddColumn, DropColumn
	OldColumn  *Column // for AlterColumn (the "before" state)
	NewColumn  *Column // for AlterColumn (the "after" state)
	Index      *Index  // for AddIndex, DropIndex; DropIndex also sets TableDef to the current table
	ForeignKey *ForeignKey
	Check      *Check   // for AddCheck, DropCheck
	Enum       *Enum    // for CreateEnum, DropEnum, AlterEnum
	OldEnum    *Enum    // for AlterEnum (the "before" state)
	TableDef   *Table   // for CreateTable (full table definition); the table for primary key ops and AlterTable
	OldTable   *Table   // for AlterTable (the "before" state); for AlterColumn, the current table when the plan changes its default character set
	PrimaryKey []string // for AddPrimaryKey, DropPrimaryKey: the key's columns

	// View is the view of CreateView, DropView and ReplaceView, and the materialized view
	// of AddIndex and DropIndex on one (Table is then its name). OldView is the current
	// view that ReplaceView replaces.
	View    *View `json:",omitempty"`
	OldView *View `json:",omitempty"`

	// Sequence is the sequence of CreateSequence, DropSequence and AlterSequence, and
	// OldSequence the current one that AlterSequence changes.
	Sequence    *Sequence `json:",omitempty"`
	OldSequence *Sequence `json:",omitempty"`

	// Extension is the extension of CreateExtension, DropExtension and AlterExtension,
	// and OldExtension the current one that AlterExtension changes.
	Extension    *Extension `json:",omitempty"`
	OldExtension *Extension `json:",omitempty"`

	// Function is the function or procedure of CreateFunction, DropFunction and
	// ReplaceFunction, and OldFunction the current one that ReplaceFunction replaces, or
	// that a CreateFunction with Rebuild creates again.
	Function    *Function `json:",omitempty"`
	OldFunction *Function `json:",omitempty"`

	// Trigger is the trigger of CreateTrigger, DropTrigger and ReplaceTrigger, on table
	// (or with TriggerOnView, view) Table, and OldTrigger the current one that
	// ReplaceTrigger replaces, or that a CreateTrigger with Rebuild creates again.
	Trigger       *Trigger `json:",omitempty"`
	OldTrigger    *Trigger `json:",omitempty"`
	TriggerOnView bool     `json:",omitempty"`

	// Late marks a CreateFunction or ReplaceFunction whose arguments or result use the
	// row type of a table (LateAfterTables) or of a view (LateAfterViews), so it comes
	// after them.
	Late int `json:"-"`

	// Rebuild marks the DropColumn and AddColumn that re-create a column the database
	// can't change in place, such as a computed column whose expression changes. The
	// DropColumn also sets NewColumn to the column added back. It also marks the DropView
	// and CreateView that re-create a view, for a change PostgreSQL can't make in place
	// or a change of a table or view it uses, and the DropFunction and CreateFunction
	// that re-create a routine the database can't replace in place.
	Rebuild bool `json:",omitempty"`
}

// Values of Operation.Late.
const (
	LateAfterTables = 1
	LateAfterViews  = 2
)

// Priority returns the execution priority for dependency ordering.
// Lower numbers execute first.
func (o Operation) Priority() int {
	switch o.Type {
	case OpCreateSchema:
		return -30 // first: everything created in the schema needs it
	case OpDropTrigger:
		return -15 // before the functions, columns and views it uses change
	case OpCreateExtension, OpAlterExtension:
		return -20 // before the types, tables and views that may use what it installs
	case OpDropView:
		return -10 // before the tables, columns and views they use change
	case OpAlterSequence:
		return 0 // before a column it is owned by is dropped (an owner it leaves is released first)
	case OpDropForeignKey:
		return 0
	case OpDropIndex:
		return 10
	case OpDropPrimaryKey:
		return 10 // after the foreign keys that use it, before DROP COLUMN removes it
	case OpDropColumn:
		return 20
	case OpDropTable:
		return 30
	case OpDropFunction:
		if o.Rebuild {
			return 38 // after what uses it is dropped, before it is created again
		}
		return 95 // after the defaults, checks and tables that use it change, before the types it uses
	case OpCreateFunction, OpReplaceFunction:
		switch o.Late {
		case LateAfterTables:
			return 105 // after the tables whose row types it uses, before the views that may call it
		case LateAfterViews:
			return 115 // after the views whose row types it uses
		}
		// With the types and sequences it may use, before the tables whose defaults and
		// checks may call it. diffFunctions comes after diffEnums and diffSequences.
		return 40
	case OpCreateTable:
		return 40
	case OpAddColumn, OpAlterTable:
		return 50 // AlterTable comes first: diffTable emits it before the table's columns, which it gives a default
	case OpAlterColumn:
		return 60
	case OpAddIndex, OpAddPrimaryKey:
		if o.View != nil {
			return 120 // an index of a materialized view, once the view exists
		}
		return 70 // after columns exist, before foreign keys that may reference them
	case OpAddCheck:
		return 80
	case OpAddForeignKey:
		return 90
	case OpDropEnum:
		return 100 // after the tables and columns that use the type are dropped or changed
	case OpCreateView, OpReplaceView:
		return 110 // once the tables, columns, types and functions they use exist
	case OpCreateSequence:
		return 40 // before create table (defaults may use it); diffSequences comes before the tables
	case OpDropSequence:
		return 100 // after the defaults that use it are changed, and the tables that own it dropped
	case OpCreateEnum:
		return 40 // before create table (tables may reference enums)
	case OpAlterEnum:
		return 40
	case OpDropCheck:
		return 0 // drop constraints early
	case OpCreateTrigger, OpReplaceTrigger:
		return 125 // once its table or view, columns and function exist
	case OpDropExtension:
		return 140 // last: after everything that used it is dropped or changed
	default:
		return 130
	}
}

// Describe names the operation and the object it applies to, for error messages,
// e.g. `AlterColumn on column "email" of table "users"`.
func (o Operation) Describe() string {
	table := fmt.Sprintf("%q", o.Table)
	if o.SchemaName != "" && o.SchemaName != "public" {
		table = fmt.Sprintf("%q.%q", o.SchemaName, o.Table)
	}
	switch {
	case o.Type == OpCreateSchema:
		return fmt.Sprintf("%s %q", o.Type, o.SchemaName)
	case o.View != nil && o.Index != nil:
		return fmt.Sprintf("%s on index %q of materialized view %q", o.Type, o.Index.Name, o.View.Label())
	case o.View != nil:
		return fmt.Sprintf("%s on %s %q", o.Type, o.View.Kind(), o.View.Label())
	case o.Extension != nil:
		return fmt.Sprintf("%s on extension %q", o.Type, o.Extension.Name)
	case o.Trigger != nil:
		kind := "table"
		if o.TriggerOnView {
			kind = "view"
		}
		return fmt.Sprintf("%s on trigger %q of %s %s", o.Type, o.Trigger.Name, kind, table)
	case o.Function != nil:
		return fmt.Sprintf("%s on %s %q", o.Type, o.Function.Kind(), o.Function.Label(""))
	case o.Sequence != nil:
		return fmt.Sprintf("%s on sequence %q", o.Type, o.Sequence.Label())
	case o.Enum != nil:
		return fmt.Sprintf("%s on enum %q", o.Type, o.Enum.Name)
	case o.NewColumn != nil:
		return fmt.Sprintf("%s on column %q of table %s", o.Type, o.NewColumn.Name, table)
	case o.Column != nil:
		return fmt.Sprintf("%s on column %q of table %s", o.Type, o.Column.Name, table)
	case o.Index != nil:
		return fmt.Sprintf("%s on index %q of table %s", o.Type, o.Index.Name, table)
	case o.ForeignKey != nil:
		return fmt.Sprintf("%s on foreign key %q of table %s", o.Type, o.ForeignKey.Name, table)
	case o.Check != nil:
		return fmt.Sprintf("%s on check %q of table %s", o.Type, o.Check.Name, table)
	case len(o.PrimaryKey) > 0:
		return fmt.Sprintf("%s (%s) on table %s", o.Type, strings.Join(o.PrimaryKey, ", "), table)
	default:
		return fmt.Sprintf("%s on table %s", o.Type, table)
	}
}
