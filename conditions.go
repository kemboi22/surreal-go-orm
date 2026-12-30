package surrealgoorm

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// Where filters by comparing column with value, which is always sent as a
// bound parameter:
//
//	q.Where("age", ">=", 18)
//
// column may be an expression such as "string::lowercase(email)", so never
// build it from untrusted input.
func (m Model[T]) Where(column, operator string, value any) *Model[T] {
	return m.where(false, column, operator, value)
}

// OrWhere is Where joined with OR. AND binds tighter than OR; use WhereGroup
// to control grouping.
func (m Model[T]) OrWhere(column, operator string, value any) *Model[T] {
	return m.where(true, column, operator, value)
}

func (m Model[T]) where(or bool, column, operator string, value any) *Model[T] {
	c := m.clone()
	col, err := quoteColumn(column)
	if err != nil {
		if strings.TrimSpace(column) == "" {
			return c.fail(err)
		}
		col = column
	}
	if !operatorRe.MatchString(operator) {
		return c.fail(fmt.Errorf("surrealgoorm: invalid operator %q", operator))
	}
	sql := col + " " + operator + " " + c.bind(c.columnValue(column, value))
	if err != nil {
		sql = "(" + sql + ")"
	}
	c.state.conds = append(c.state.conds, condition{sql: sql, or: or})
	return c
}

// WhereEq filters by equality.
func (m Model[T]) WhereEq(column string, value any) *Model[T] {
	return m.whereColumn(false, column, "%s = %s", value)
}

// OrWhereEq is WhereEq joined with OR.
func (m Model[T]) OrWhereEq(column string, value any) *Model[T] {
	return m.whereColumn(true, column, "%s = %s", value)
}

// WhereNot filters by inequality.
func (m Model[T]) WhereNot(column string, value any) *Model[T] {
	return m.whereColumn(false, column, "%s != %s", value)
}

// WhereIn filters records whose column equals one of values.
func (m Model[T]) WhereIn(column string, values []any) *Model[T] {
	return m.whereColumn(false, column, "%s IN %s", nonNil(values))
}

// WhereNotIn filters records whose column equals none of values.
func (m Model[T]) WhereNotIn(column string, values []any) *Model[T] {
	return m.whereColumn(false, column, "%s NOT IN %s", nonNil(values))
}

// WhereBetween filters by an inclusive range.
func (m Model[T]) WhereBetween(column string, low, high any) *Model[T] {
	return m.whereColumn(false, column, "%s >= %s", low).whereColumn(false, column, "%s <= %s", high)
}

// WhereContains filters records whose array/set field contains value.
//
//	WHERE tags CONTAINS 'vip'
func (m Model[T]) WhereContains(column string, value any) *Model[T] {
	return m.whereColumn(false, column, "%s CONTAINS %s", value)
}

// WhereContainsAny filters records whose array/set field contains at least one
// of the supplied values. With no values it adds no condition.
//
//	WHERE tags CONTAINSANY ['vip', 'lead']
func (m Model[T]) WhereContainsAny(column string, values ...any) *Model[T] {
	if len(values) == 0 {
		return m.clone()
	}
	return m.whereColumn(false, column, "%s CONTAINSANY %s", values)
}

// WhereNull matches fields that are NULL or not set at all (NONE), which is
// how nil pointers are stored.
func (m Model[T]) WhereNull(column string) *Model[T] {
	return m.whereColumn(false, column, "(%[1]s IS NONE OR %[1]s IS NULL)")
}

// WhereNotNull matches fields that hold a value.
func (m Model[T]) WhereNotNull(column string) *Model[T] {
	return m.whereColumn(false, column, "(%[1]s IS NOT NONE AND %[1]s IS NOT NULL)")
}

// WhereRaw adds a raw SurrealQL condition. Each ? is replaced by a bound
// parameter:
//
//	q.WhereRaw("string::len(name) > ? OR vip = ?", 3, true)
//
// A ? inside a string literal and the operators ??, ?: and ?= are left alone.
func (m Model[T]) WhereRaw(sql string, args ...any) *Model[T] {
	c := m.clone()
	var b strings.Builder
	var quote byte
	used := 0
	for i := 0; i < len(sql); i++ {
		ch := sql[i]
		switch {
		case quote != 0:
			if ch == '\\' && i+1 < len(sql) {
				b.WriteByte(ch)
				i++
				ch = sql[i]
			} else if ch == quote {
				quote = 0
			}
		case ch == '\'' || ch == '"' || ch == '`':
			quote = ch
		case ch == '?' && i+1 < len(sql) && strings.IndexByte("?:=.", sql[i+1]) >= 0:
			b.WriteByte(ch)
			i++
			ch = sql[i]
		case ch == '?':
			if used < len(args) {
				b.WriteString(c.bind(args[used]))
			}
			used++
			continue
		}
		b.WriteByte(ch)
	}
	if used != len(args) {
		return c.fail(fmt.Errorf("surrealgoorm: WhereRaw has %d placeholders but %d arguments", used, len(args)))
	}
	c.state.conds = append(c.state.conds, condition{sql: "(" + b.String() + ")"})
	return c
}

// WhereGroup wraps the conditions added by fn in parentheses:
//
//	q.WhereEq("active", true).WhereGroup(func(q *orm.Model[User]) *orm.Model[User] {
//	    return q.WhereEq("role", "admin").OrWhereEq("role", "owner")
//	})
func (m Model[T]) WhereGroup(fn func(*Model[T]) *Model[T]) *Model[T] {
	return m.whereGroup(false, fn)
}

// OrWhereGroup is WhereGroup joined with OR.
func (m Model[T]) OrWhereGroup(fn func(*Model[T]) *Model[T]) *Model[T] {
	return m.whereGroup(true, fn)
}

func (m Model[T]) whereGroup(or bool, fn func(*Model[T]) *Model[T]) *Model[T] {
	c := m.clone()
	inner := c.clone()
	inner.state.conds = nil
	inner = fn(inner)
	if inner == nil {
		return c.fail(errors.New("surrealgoorm: WhereGroup function returned nil"))
	}
	if inner.state.err != nil {
		return c.fail(inner.state.err)
	}
	if len(inner.state.conds) == 0 {
		return c
	}
	var b strings.Builder
	for i, cond := range inner.state.conds {
		if i > 0 {
			if cond.or {
				b.WriteString(" OR ")
			} else {
				b.WriteString(" AND ")
			}
		}
		b.WriteString(cond.sql)
	}
	c.state.args = inner.state.args
	c.state.conds = append(c.state.conds, condition{sql: "(" + b.String() + ")", or: or})
	return c
}

// whereColumn adds a condition on a validated column. format receives the
// column and, when a value is given, its placeholder.
func (m Model[T]) whereColumn(or bool, column, format string, value ...any) *Model[T] {
	c := m.clone()
	col, err := quoteColumn(column)
	if err != nil {
		return c.fail(err)
	}
	parts := []any{col}
	if len(value) > 0 {
		parts = append(parts, c.bind(c.columnValue(column, value[0])))
	}
	c.state.conds = append(c.state.conds, condition{sql: fmt.Sprintf(format, parts...), or: or})
	return c
}

// columnValue turns string ids into record ids when column holds record links,
// because SurrealDB never considers 'user:abc' equal to user:abc.
func (m Model[T]) columnValue(column string, value any) any {
	isID := column == "id"
	if !isID && !m.meta.links[column] {
		return value
	}
	convert := func(v any) any {
		if isID {
			return m.recordID(v)
		}
		if s, ok := v.(string); ok {
			if rid, ok := parseRecordID(s); ok {
				return rid
			}
		}
		return v
	}
	rv := reflect.ValueOf(value)
	if rv.Kind() == reflect.Slice {
		out := make([]any, rv.Len())
		for i := range out {
			out[i] = convert(rv.Index(i).Interface())
		}
		return out
	}
	if value == nil {
		return nil
	}
	return convert(value)
}

func nonNil(values []any) []any {
	if values == nil {
		return []any{}
	}
	return values
}
