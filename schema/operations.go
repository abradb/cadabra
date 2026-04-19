package schema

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
	Index      *Index
	ForeignKey *ForeignKey
	Check      *Check  // for AddCheck, DropCheck
	Enum       *Enum   // for CreateEnum, DropEnum, AlterEnum
	OldEnum    *Enum   // for AlterEnum (the "before" state)
	TableDef   *Table  // for CreateTable (full table definition)
}

// Priority returns the execution priority for dependency ordering.
// Lower numbers execute first.
func (o Operation) Priority() int {
	switch o.Type {
	case OpDropForeignKey:
		return 0
	case OpDropIndex:
		return 1
	case OpDropColumn:
		return 2
	case OpDropTable:
		return 3
	case OpCreateTable:
		return 4
	case OpAddColumn:
		return 5
	case OpAlterColumn:
		return 6
	case OpAddIndex:
		return 7
	case OpAddCheck:
		return 8
	case OpAddForeignKey:
		return 9
	case OpDropEnum:
		return 3 // after drop table dependencies
	case OpCreateEnum:
		return 4 // before create table (tables may reference enums)
	case OpAlterEnum:
		return 4
	case OpDropCheck:
		return 0 // drop constraints early
	default:
		return 10
	}
}
