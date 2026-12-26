package surrealgoorm

import (
	"context"
	"fmt"
	"strings"

	"github.com/surrealdb/surrealdb.go"
)

// Schema creates and changes tables. With a nil Db the callbacks run but
// nothing is sent, which is handy for inspecting a definition in tests.
type Schema struct {
	Db *surrealdb.DB
}

// CreateTable defines a table with its columns and indexes in one transaction.
// Anything that already exists is left as it is, so it is safe to run again;
// use AlterTable to change a definition.
func (s Schema) CreateTable(ctx context.Context, name string, fn func(*Table)) error {
	table := &Table{Name: name}
	fn(table)
	const mode = "IF NOT EXISTS "
	return s.define(ctx, table, append([]string{table.tableSQL(mode)}, table.columnSQL(mode)...))
}

// AlterTable adds the given columns and indexes to a table, replacing any
// definition with the same name. Other columns are untouched.
func (s Schema) AlterTable(ctx context.Context, name string, fn func(*Table)) error {
	table := &Table{Name: name}
	fn(table)
	return s.define(ctx, table, table.columnSQL("OVERWRITE "))
}

func (s Schema) define(ctx context.Context, table *Table, statements []string) error {
	if s.Db == nil || len(statements) == 0 {
		return nil
	}
	if !validIdentifier(table.Name) {
		return fmt.Errorf("surrealgoorm: invalid table name %q", table.Name)
	}
	for _, col := range table.Columns {
		if _, err := quoteColumn(col.Name); err != nil {
			return err
		}
	}
	return Exec(ctx, s.Db, "BEGIN;\n"+strings.Join(statements, "\n")+"\nCOMMIT;", nil)
}

// DropTable removes a table and all its records, if it exists.
func (s Schema) DropTable(ctx context.Context, name string) error {
	if !validIdentifier(name) {
		return fmt.Errorf("surrealgoorm: invalid table name %q", name)
	}
	return s.Exec(ctx, "REMOVE TABLE IF EXISTS "+name+";")
}

// DropColumn removes a column definition. Stored values are kept.
func (s Schema) DropColumn(ctx context.Context, table, column string) error {
	col, err := quoteColumn(column)
	if err != nil {
		return err
	}
	if !validIdentifier(table) {
		return fmt.Errorf("surrealgoorm: invalid table name %q", table)
	}
	return s.Exec(ctx, "REMOVE FIELD IF EXISTS "+col+" ON "+table+";")
}

// DropIndex removes an index by name, e.g. "email_unique".
func (s Schema) DropIndex(ctx context.Context, table, index string) error {
	if !validIdentifier(table) || !validIdentifier(index) {
		return fmt.Errorf("surrealgoorm: invalid index %q on %q", index, table)
	}
	return s.Exec(ctx, "REMOVE INDEX IF EXISTS "+index+" ON "+table+";")
}

// Exec runs raw SurrealQL.
func (s Schema) Exec(ctx context.Context, sql string) error {
	if s.Db == nil {
		return nil
	}
	return Exec(ctx, s.Db, sql, nil)
}
