package surrealgoorm

import (
	"context"
	"math"
)

// Count returns the number of matching records. Like every aggregate it
// ignores Limit, Offset and ordering.
func (m Model[T]) Count(ctx context.Context) (int, error) {
	val, err := m.aggregate(ctx, "count()")
	return toInt(val), err
}

// Exists reports whether any record matches, reading at most one.
func (m Model[T]) Exists(ctx context.Context) (bool, error) {
	if m.state.err != nil {
		return false, m.state.err
	}
	q := m.Limit(1)
	q.state.order = nil
	res, err := run[[]any](ctx, m.client, q.selectSQL(m.table, "VALUE id"), q.vars())
	if err != nil {
		return false, err
	}
	return len(res) > 0 && len(res[0].Result) > 0, nil
}

// Sum returns the total of column, or 0 when nothing matches.
func (m Model[T]) Sum(ctx context.Context, column string) (float64, error) {
	return m.mathAggregate(ctx, "math::sum", column)
}

// Avg returns the mean of column, or 0 when nothing matches.
func (m Model[T]) Avg(ctx context.Context, column string) (float64, error) {
	return m.mathAggregate(ctx, "math::mean", column)
}

// Min returns the smallest value of column, or 0 when nothing matches.
func (m Model[T]) Min(ctx context.Context, column string) (float64, error) {
	return m.mathAggregate(ctx, "math::min", column)
}

// Max returns the largest value of column, or 0 when nothing matches.
func (m Model[T]) Max(ctx context.Context, column string) (float64, error) {
	return m.mathAggregate(ctx, "math::max", column)
}

func (m Model[T]) mathAggregate(ctx context.Context, fn, column string) (float64, error) {
	col, err := quoteColumn(column)
	if err != nil {
		return 0, err
	}
	val, err := m.aggregate(ctx, fn+"("+col+")")
	f, _ := toFloat64(val)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		f = 0 // what SurrealDB reports for an empty set
	}
	return f, err
}

func (m *Model[T]) aggregateSQL(expr string) string {
	return "SELECT " + expr + " AS _agg FROM " + m.table + m.whereSQL() + " GROUP ALL"
}

func (m Model[T]) aggregate(ctx context.Context, expr string) (any, error) {
	if m.state.err != nil {
		return nil, m.state.err
	}
	rows, err := m.queryMaps(ctx, m.aggregateSQL(expr), m.vars())
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0]["_agg"], nil
}
