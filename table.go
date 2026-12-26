package surrealgoorm

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/surrealdb/surrealdb.go/pkg/models"
)

type Table struct {
	Name    string
	Columns []*Column

	schemaless bool
	from, to   string // set for graph edge tables
	statements []func(mode string) string
}

func (t *Table) addColumn(name, typ string) *Column {
	c := &Column{
		Name: name,
		Type: typ,
	}
	t.Columns = append(t.Columns, c)
	return c
}

func (t *Table) ID() *Column {
	return t.addColumn("id", "record<"+t.Name+">")
}

func (t *Table) String(name string) *Column {
	return t.addColumn(name, "string")
}
func (t *Table) Int(name string) *Column {
	return t.addColumn(name, "int")
}

func (t *Table) Bool(name string) *Column {
	return t.addColumn(name, "bool")
}
func (t *Table) Array(name string) *Column {
	return t.addColumn(name, "array")
}
func (t *Table) Bytes(name string) *Column {
	return t.addColumn(name, "bytes")
}
func (t *Table) Datetime(name string) *Column {
	return t.addColumn(name, "datetime")
}
func (t *Table) Decimal(name string) *Column {
	return t.addColumn(name, "decimal")
}
func (t *Table) Duration(name string) *Column {
	return t.addColumn(name, "duration")
}
func (t *Table) Float(name string) *Column {
	return t.addColumn(name, "float")
}
func (t *Table) Geometry(name, typ string) *Column {
	return t.addColumn(name, "geometry<"+typ+">")
}
func (t *Table) Number(name string) *Column {
	return t.addColumn(name, "number")
}
func (t *Table) Object(name string) *Column {
	return t.addColumn(name, "object")
}
func (t *Table) Regex(name string) *Column {
	return t.addColumn(name, "regex")
}

// Record adds a link to a record of another table.
func (t *Table) Record(name, table string) *Column {
	return t.addColumn(name, "record<"+table+">")
}

// ArrayOf adds a typed array, e.g. ArrayOf("tags", "string").
func (t *Table) ArrayOf(name, typ string) *Column {
	return t.addColumn(name, "array<"+typ+">")
}

// UUID adds a uuid column.
func (t *Table) UUID(name string) *Column {
	return t.addColumn(name, "uuid")
}

// Column adds a column of any SurrealDB type, e.g. "set<int>" or "'a' | 'b'".
func (t *Table) Column(name, typ string) *Column {
	return t.addColumn(name, typ)
}

// Timestamps adds the created_at and updated_at columns the ORM maintains.
func (t *Table) Timestamps() {
	t.Datetime("created_at")
	t.Datetime("updated_at")
}

// SoftDeletes adds the deleted_at column that enables soft deletes.
func (t *Table) SoftDeletes() {
	t.Datetime("deleted_at").Nullable()
}

// Schemaless accepts fields that are not declared on the table.
func (t *Table) Schemaless() { t.schemaless = true }

// Edge turns the table into a graph edge between two tables, for Relate.
func (t *Table) Edge(from, to string) { t.from, t.to = from, to }

// Index adds an index over one or more columns.
func (t *Table) Index(columns ...string) { t.index(columns, "") }

// UniqueIndex adds a unique index over one or more columns.
func (t *Table) UniqueIndex(columns ...string) { t.index(columns, " UNIQUE") }

// VectorIndex adds an HNSW index for nearest-neighbour search. distance is a
// SurrealDB metric such as "COSINE" or "EUCLIDEAN".
func (t *Table) VectorIndex(column string, dimension int, distance string) {
	t.index([]string{column}, fmt.Sprintf(" HNSW DIMENSION %d DIST %s", dimension, distance))
}

func (t *Table) index(columns []string, suffix string) {
	name := strings.NewReplacer(".", "_", "*", "all").Replace(strings.Join(columns, "_"))
	if suffix == " UNIQUE" {
		name += "_unique"
	} else {
		name += "_index"
	}
	t.statements = append(t.statements, func(mode string) string {
		return fmt.Sprintf("DEFINE INDEX %s%s ON %s FIELDS %s%s;", mode, name, t.Name, strings.Join(columns, ", "), suffix)
	})
}

// Raw adds a statement that runs after the table is defined.
func (t *Table) Raw(statement string) {
	t.statements = append(t.statements, func(string) string {
		return strings.TrimRight(statement, "; \n") + ";"
	})
}

// Build returns the statements that define the table.
func (t *Table) Build() string {
	return strings.Join(append([]string{t.tableSQL("")}, t.columnSQL("")...), "\n")
}

func (t *Table) tableSQL(mode string) string {
	schema := "SCHEMAFULL"
	if t.schemaless {
		schema = "SCHEMALESS"
	}
	if t.from != "" {
		schema += fmt.Sprintf(" TYPE RELATION IN %s OUT %s", t.from, t.to)
	}
	return fmt.Sprintf("DEFINE TABLE %s%s %s;", mode, t.Name, schema)
}

// columnSQL defines the columns and indexes. mode is "", "IF NOT EXISTS " or
// "OVERWRITE ".
func (t *Table) columnSQL(mode string) []string {
	var parts []string
	for _, col := range t.Columns {
		if col.Name == "id" {
			continue
		}
		typ := col.Type
		if col.Optional {
			typ = "option<" + typ + ">"
		}
		field := fmt.Sprintf("DEFINE FIELD %s%s ON %s type %s", mode, col.Name, t.Name, typ)
		if col.Optional && col.Type == "object" {
			field += " FLEXIBLE"
		}
		switch {
		case col.defaultExpr != "":
			field += " DEFAULT " + col.defaultExpr
		case col.DefaultValue != nil:
			field += " DEFAULT " + formatValue(col.DefaultValue)
		}
		if col.readOnly {
			field += " READONLY"
		}
		if col.assert != "" {
			field += " ASSERT " + col.assert
		}
		parts = append(parts, field+";")
		if col.IsUnique {
			parts = append(parts, fmt.Sprintf("DEFINE INDEX %s%s_unique ON %s FIELDS %s UNIQUE;", mode, col.Name, t.Name, col.Name))
		}
		if col.indexed {
			parts = append(parts, fmt.Sprintf("DEFINE INDEX %s%s_index ON %s FIELDS %s;", mode, col.Name, t.Name, col.Name))
		}
	}
	for _, stmt := range t.statements {
		parts = append(parts, stmt(mode))
	}
	return parts
}

// formatValue renders v as a SurrealQL literal.
func formatValue(v any) string {
	switch val := v.(type) {
	case nil:
		return "NONE"
	case string:
		return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(val) + "'"
	case time.Time:
		return "d'" + val.UTC().Format(time.RFC3339Nano) + "'"
	case time.Duration:
		return strconv.FormatInt(int64(val), 10) + "ns"
	case models.RecordID:
		return val.String()
	case *models.RecordID:
		return val.String()
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return formatValue(rv.String())
	case reflect.Pointer:
		if rv.IsNil() {
			return "NONE"
		}
		return formatValue(rv.Elem().Interface())
	case reflect.Slice, reflect.Array:
		items := make([]string, rv.Len())
		for i := range items {
			items[i] = formatValue(rv.Index(i).Interface())
		}
		return "[" + strings.Join(items, ", ") + "]"
	case reflect.Map:
		items := make([]string, 0, rv.Len())
		for iter := rv.MapRange(); iter.Next(); {
			items = append(items, formatValue(fmt.Sprint(iter.Key().Interface()))+": "+formatValue(iter.Value().Interface()))
		}
		sort.Strings(items)
		return "{ " + strings.Join(items, ", ") + " }"
	}
	return fmt.Sprint(v)
}
