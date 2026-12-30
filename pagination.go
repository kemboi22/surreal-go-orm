package surrealgoorm

import (
	"context"
	"errors"
	"iter"
	"reflect"
	"slices"
)

type Pagination[T any] struct {
	Data        []T   `json:"data"`
	Total       int64 `json:"total"`
	PerPage     int   `json:"per_page"`
	CurrentPage int   `json:"current_page"`
	LastPage    int   `json:"last_page"`
	From        int   `json:"from"`
	To          int   `json:"to"`
}

// Paginate returns one page together with the total count. Both are fetched in
// a single round trip. page starts at 1; perPage defaults to 15.
func (m Model[T]) Paginate(ctx context.Context, page, perPage int) (*Pagination[T], error) {
	if m.state.err != nil {
		return nil, m.state.err
	}
	page = max(page, 1)
	if perPage < 1 {
		perPage = 15
	}
	q := m.Offset((page - 1) * perPage).Limit(perPage)
	sql := q.selectSQL(q.table, "") + "; " + q.aggregateSQL("count()")
	res, err := runQuery(ctx, m.client, sql, q.vars())
	if err != nil {
		return nil, err
	}
	if len(res) != 2 {
		return nil, errors.New("surrealgoorm: unexpected pagination response")
	}
	rows, err := decodeRows[T](res[0].Result)
	if err != nil {
		return nil, err
	}
	if err := m.eagerLoad(ctx, rows); err != nil {
		return nil, err
	}
	out := &Pagination[T]{Data: rows, PerPage: perPage, CurrentPage: page}
	if counts := res[1].Result; len(counts) > 0 {
		out.Total = int64(toInt(counts[0]["_agg"]))
	}
	out.LastPage = max(int((out.Total+int64(perPage)-1)/int64(perPage)), 1)
	if len(rows) > 0 {
		out.From = (page-1)*perPage + 1
		out.To = out.From + len(rows) - 1
	}
	return out, nil
}

// Each streams every matching record in id order, reading batchSize records
// at a time (default 500). It seeks past the last id instead of using an
// offset, so the cost per batch stays flat however large the table is.
//
//	for user, err := range orm.Query[User](db).Each(ctx, 500) {
//	    if err != nil {
//	        return err
//	    }
//	    ...
//	}
func (m Model[T]) Each(ctx context.Context, batchSize int) iter.Seq2[*T, error] {
	if batchSize < 1 {
		batchSize = 500
	}
	return func(yield func(*T, error) bool) {
		q := m.clone()
		if len(q.state.order) > 0 || q.state.limit >= 0 || q.state.start > 0 {
			q.fail(errors.New("surrealgoorm: Each cannot be combined with OrderBy, Limit or Offset"))
		}
		if q.state.err != nil {
			yield(nil, q.state.err)
			return
		}
		if len(q.state.fields) > 0 && !slices.Contains(q.state.fields, "id") && !slices.Contains(q.state.fields, "*") {
			q.state.fields = append(q.state.fields, "id")
		}
		// Group the caller's conditions so an OR cannot bypass the cursor.
		base := q.clone()
		base.state.conds = nil
		base = base.WhereGroup(func(g *Model[T]) *Model[T] {
			g.state.conds = q.state.conds
			return g
		}).OrderBy("id").Limit(batchSize)

		next := base
		for {
			sql, vars := next.ToBuildSQL()
			raw, err := m.queryMaps(ctx, sql, vars)
			if err != nil {
				yield(nil, err)
				return
			}
			rows, err := decodeRows[T](raw)
			if err == nil {
				err = m.eagerLoad(ctx, rows)
			}
			if err != nil {
				yield(nil, err)
				return
			}
			for i := range rows {
				if !yield(&rows[i], nil) {
					return
				}
			}
			if len(raw) < batchSize {
				return
			}
			next = base.Where("id", ">", raw[len(raw)-1]["id"])
		}
	}
}

// Pluck returns a single column of every matching record:
//
//	emails, err := orm.Query[User](db).Pluck[string](ctx, "email")
//
// Records where the column is not set yield V's zero value.
func (m *Model[T]) Pluck[V any](ctx context.Context, column string) ([]V, error) {
	if m.state.err != nil {
		return nil, m.state.err
	}
	col, err := quoteColumn(column)
	if err != nil {
		return nil, err
	}
	res, err := run[[]any](ctx, m.client, m.selectSQL(m.table, "VALUE "+col), m.vars())
	if err != nil || len(res) == 0 {
		return nil, err
	}
	out := make([]V, len(res[0].Result))
	for i, v := range res[0].Result {
		if err := decodeValue(v, reflect.ValueOf(&out[i]).Elem()); err != nil {
			return nil, err
		}
	}
	return out, nil
}
