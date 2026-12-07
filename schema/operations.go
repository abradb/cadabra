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

	// Rebuild marks the DropColumn and AddColumn that re-create a column the database
	// can't change in place, such as a computed column whose expression changes. The
	// DropColumn also sets NewColumn to the column added back. It also marks the DropView
	// and CreateView that re-create a view, for a change PostgreSQL can't make in place
	// or a change of a table or view it uses.
	Rebuild bool `json:",omitempty"`
}

// Priority returns the execution priority for dependency ordering.
// Lower numbers execute first.
func (o Operation) Priority() int {
	switch o.Type {
	case OpCreateSchema:
		return -3 // first: everything created in the schema needs it
	case OpCreateExtension, OpAlterExtension:
		return -2 // before the types, tables and views that may use what it installs
	case OpDropView:
		return -1 // before the tables, columns and views they use change
	case OpAlterSequence:
		return 0 // before a column it is owned by is dropped (an owner it leaves is released first)
	case OpDropForeignKey:
		return 0
	case OpDropIndex:
		return 1
	case OpDropPrimaryKey:
		return 1 // after the foreign keys that use it, before DROP COLUMN removes it
	case OpDropColumn:
		return 2
	case OpDropTable:
		return 3
	case OpCreateTable:
		return 4
	case OpAddColumn, OpAlterTable:
		return 5 // AlterTable comes first: diffTable emits it before the table's columns, which it gives a default
	case OpAlterColumn:
		return 6
	case OpAddIndex, OpAddPrimaryKey:
		if o.View != nil {
			return 12 // an index of a materialized view, once the view exists
		}
		return 7 // after columns exist, before foreign keys that may reference them
	case OpAddCheck:
		return 8
	case OpAddForeignKey:
		return 9
	case OpDropEnum:
		return 10 // after the tables and columns that use the type are dropped or changed
	case OpCreateView, OpReplaceView:
		return 11 // once the tables, columns and types they use exist
	case OpCreateSequence:
		return 4 // before create table (defaults may use it); diffSequences comes before the tables
	case OpDropSequence:
		return 10 // after the defaults that use it are changed, and the tables that own it dropped
	case OpCreateEnum:
		return 4 // before create table (tables may reference enums)
	case OpAlterEnum:
		return 4
	case OpDropCheck:
		return 0 // drop constraints early
	case OpDropExtension:
		return 14 // last: after everything that used it is dropped or changed
	default:
		return 13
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
