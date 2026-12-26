package surrealgoorm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/surrealdb/surrealdb.go/contrib/surrealql"
)

// ErrNotFound is returned when an operation targets a record that does not
// exist or is hidden by the soft delete scope.
var ErrNotFound = errors.New("surrealgoorm: record not found")

// Create inserts data and fills it with the stored record, including the
// generated id. Any id already set on data is ignored; see CreateWithID.
func (m Model[T]) Create(ctx context.Context, data *T) (*T, error) {
	return m.create(ctx, data, "CREATE "+m.table, nil)
}

// CreateWithID inserts data under an explicit record id. It fails if the
// record already exists.
func (m Model[T]) CreateWithID(ctx context.Context, id any, data *T) (*T, error) {
	return m.create(ctx, data, "CREATE $rid", map[string]any{"rid": m.recordID(id)})
}

func (m Model[T]) create(ctx context.Context, data *T, stmt string, vars map[string]any) (*T, error) {
	if m.state.err != nil {
		return nil, m.state.err
	}
	attrs, err := m.prepareCreate(data)
	if err != nil {
		return nil, err
	}
	if vars == nil {
		vars = map[string]any{}
	}
	vars["data"] = attrs
	rows, err := m.queryMaps(ctx, stmt+" CONTENT $data RETURN AFTER", vars)
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		if err := mapToStruct(rows[0], data); err != nil {
			return nil, err
		}
	}
	fireHook(data, hookCreated)
	fireHook(data, hookSaved)
	return data, nil
}

// prepareCreate runs the before-hooks and returns the attributes to store.
func (m Model[T]) prepareCreate(data *T) (map[string]any, error) {
	if err := fireHook(data, hookSaving); err != nil {
		return nil, err
	}
	if err := fireHook(data, hookCreating); err != nil {
		return nil, err
	}
	attrs, err := structToMap(data)
	if err != nil {
		return nil, err
	}
	delete(attrs, "id")
	applyTimestamps(attrs, data, true, m.meta)
	for k, v := range m.encodeLinks(attrs) {
		if v == nil {
			delete(attrs, k)
		}
	}
	return attrs, nil
}

// encodeLinks converts orm:"link" strings in attrs to record ids, in place.
// Empty links become nil.
func (m Model[T]) encodeLinks(attrs map[string]any) map[string]any {
	for name := range m.meta.links {
		if s, ok := attrs[name].(string); ok && s == "" {
			attrs[name] = nil
		} else if ok {
			attrs[name] = m.columnValue(name, s)
		}
	}
	return attrs
}

// CreateMany inserts all records with one statement and fills data with the
// stored rows. Hooks run for every record.
func (m Model[T]) CreateMany(ctx context.Context, data []T) ([]T, error) {
	if m.state.err != nil {
		return nil, m.state.err
	}
	if len(data) == 0 {
		return data, nil
	}
	items := make([]map[string]any, len(data))
	for i := range data {
		attrs, err := m.prepareCreate(&data[i])
		if err != nil {
			return nil, fmt.Errorf("record %d: %w", i, err)
		}
		items[i] = attrs
	}
	rows, err := m.queryMaps(ctx, "INSERT INTO "+m.table+" $data RETURN AFTER", map[string]any{"data": items})
	if err != nil {
		return nil, err
	}
	if len(rows) != len(data) {
		return nil, fmt.Errorf("surrealgoorm: inserted %d records but got %d back", len(data), len(rows))
	}
	for i := range data {
		if err := mapToStruct(rows[i], &data[i]); err != nil {
			return nil, err
		}
		fireHook(&data[i], hookCreated)
		fireHook(&data[i], hookSaved)
	}
	return data, nil
}

// CreateFromMap creates a record from attrs, honouring fillable and guarded.
func (m Model[T]) CreateFromMap(ctx context.Context, attrs map[string]any) (*T, error) {
	data, err := m.newFromMap(attrs)
	if err != nil {
		return nil, err
	}
	return m.Create(ctx, data)
}

func (m Model[T]) newFromMap(attrs map[string]any) (*T, error) {
	data := new(T)
	return data, applyMapToStruct(data, m.filterAttrs(attrs))
}

// Upsert creates the record or merges data into the existing one, in a single
// atomic statement. created_at is kept when the record already exists. Only
// the Saving and Saved hooks run, since the outcome is decided by the database.
func (m Model[T]) Upsert(ctx context.Context, id any, data *T) (*T, error) {
	if m.state.err != nil {
		return nil, m.state.err
	}
	if err := fireHook(data, hookSaving); err != nil {
		return nil, err
	}
	attrs, err := structAttrs(data, true)
	if err != nil {
		return nil, err
	}
	created := m.prepareUpdate(attrs)
	delete(attrs, "created_at")
	delete(attrs, "deleted_at")
	vars := map[string]any{"rid": m.recordID(id)}
	sets := make([]string, 0, len(attrs)+1)
	for k, v := range attrs {
		if v == nil {
			sets = append(sets, mustQuote(k)+" = NONE")
			continue
		}
		name := "v" + strconv.Itoa(len(sets))
		vars[name] = v
		sets = append(sets, mustQuote(k)+" = $"+name)
	}
	if m.meta.byName["created_at"] != nil {
		if !hasTime(created) {
			created = time.Now().UTC()
		}
		vars["created"] = created
		sets = append(sets, "created_at = created_at ?? $created")
	}
	sql := "UPSERT $rid"
	if len(sets) > 0 {
		sql += " SET " + strings.Join(sets, ", ")
	}
	rows, err := m.queryMaps(ctx, sql+" RETURN AFTER", vars)
	if err != nil {
		return nil, err
	}
	if len(rows) > 0 {
		if err := mapToStruct(rows[0], data); err != nil {
			return nil, err
		}
	}
	fireHook(data, hookSaved)
	return data, nil
}

// prepareUpdate drops the id, bumps updated_at and encodes links. It returns
// the created_at value found in attrs.
func (m Model[T]) prepareUpdate(attrs map[string]any) (createdAt any) {
	createdAt = attrs["created_at"]
	delete(attrs, "id")
	delete(attrs, "updated_at")
	applyTimestamps(attrs, nil, false, m.meta)
	m.encodeLinks(attrs)
	return createdAt
}

// Find returns the record with the given id, or nil when there is none. The id
// may be "abc", "user:abc", an integer or a models.RecordID.
func (m Model[T]) Find(ctx context.Context, id any) (*T, error) {
	if m.state.err != nil {
		return nil, m.state.err
	}
	vars := m.vars()
	vars["rid"] = m.recordID(id)
	rows, err := m.load(ctx, m.selectSQL("$rid", ""), vars)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// FindOrFail is Find returning ErrNotFound when the record does not exist.
func (m Model[T]) FindOrFail(ctx context.Context, id any) (*T, error) {
	return orFail(m.Find(ctx, id))
}

// FindMany returns the records with the given ids. Missing ids are skipped.
func (m Model[T]) FindMany(ctx context.Context, ids ...any) ([]T, error) {
	if len(ids) == 0 {
		return nil, m.state.err
	}
	return m.WhereIn("id", ids).All(ctx)
}

// FirstOrCreate returns the first record matching attrs, or creates one from
// attrs and values.
func (m Model[T]) FirstOrCreate(ctx context.Context, attrs map[string]any, values ...map[string]any) (*T, error) {
	v, err := m.whereMap(attrs).First(ctx)
	if err != nil || v != nil {
		return v, err
	}
	return m.CreateFromMap(ctx, merge(attrs, values...))
}

// FirstOrNew is FirstOrCreate without saving the new record.
func (m Model[T]) FirstOrNew(ctx context.Context, attrs map[string]any, values ...map[string]any) (*T, error) {
	v, err := m.whereMap(attrs).First(ctx)
	if err != nil || v != nil {
		return v, err
	}
	return m.newFromMap(merge(attrs, values...))
}

// UpdateOrCreate updates the first record matching attrs with values, or
// creates one from both.
func (m Model[T]) UpdateOrCreate(ctx context.Context, attrs map[string]any, values map[string]any) (*T, error) {
	v, err := m.whereMap(attrs).First(ctx)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return m.CreateFromMap(ctx, merge(attrs, values))
	}
	id, ok := getID(v)
	if !ok {
		return nil, ErrNotFound
	}
	return m.unfiltered().Update(ctx, id, m.filterAttrs(values))
}

func merge(attrs map[string]any, more ...map[string]any) map[string]any {
	out := cloneMap(attrs)
	for _, vals := range more {
		for k, v := range vals {
			out[k] = v
		}
	}
	return out
}

// unfiltered drops the WHERE conditions but keeps the soft delete scope.
func (m Model[T]) unfiltered() *Model[T] {
	c := m.clone()
	c.state.conds, c.state.args = nil, nil
	return c
}

// Save creates the model when it has no id and updates the stored record
// otherwise. Nil pointer fields are cleared in the database. deleted_at is
// never written; use Delete and Restore.
func (m Model[T]) Save(ctx context.Context, model *T) (*T, error) {
	id, ok := getID(model)
	if !ok {
		return m.Create(ctx, model)
	}
	if err := fireHook(model, hookSaving); err != nil {
		return nil, err
	}
	if err := fireHook(model, hookUpdating); err != nil {
		return nil, err
	}
	attrs, err := structAttrs(model, true)
	if err != nil {
		return nil, err
	}
	delete(attrs, "deleted_at")
	if _, isTime := attrs["created_at"].(time.Time); !isTime || !hasTime(attrs["created_at"]) {
		delete(attrs, "created_at")
	}
	m.prepareUpdate(attrs)
	rows, err := m.updateByID(ctx, id, attrs)
	if err != nil {
		return nil, err
	}
	if err := mapToStruct(rows, model); err != nil {
		return nil, err
	}
	fireHook(model, hookUpdated)
	fireHook(model, hookSaved)
	return model, nil
}

// Update changes the given columns of one record and returns the result. A nil
// value clears the column. It returns ErrNotFound when the record does not
// exist.
//
// Models without Saving or Updating hooks are updated in a single round trip.
// Otherwise the record is loaded first; the hooks see the new values and may
// change the model further.
func (m Model[T]) Update(ctx context.Context, id any, data map[string]any) (*T, error) {
	if m.state.err != nil {
		return nil, m.state.err
	}
	updates := cloneMap(data)
	if implements[T, SavingHook]() || implements[T, UpdatingHook]() {
		if err := m.runUpdateHooks(ctx, id, updates); err != nil {
			return nil, err
		}
	}
	m.prepareUpdate(updates)
	row, err := m.updateByID(ctx, id, updates)
	if err != nil {
		return nil, err
	}
	out := new(T)
	if err := mapToStruct(row, out); err != nil {
		return nil, err
	}
	fireHook(out, hookUpdated)
	fireHook(out, hookSaved)
	return out, nil
}

func implements[T, I any]() bool {
	_, ok := any((*T)(nil)).(I)
	return ok
}

// runUpdateHooks fires the before-hooks on the record with updates applied and
// adds whatever the hooks changed to updates.
func (m Model[T]) runUpdateHooks(ctx context.Context, id any, updates map[string]any) error {
	model, err := m.unprojected().FindOrFail(ctx, id)
	if err != nil {
		return err
	}
	if err := applyMapToStruct(model, updates); err != nil {
		return err
	}
	before, err := structAttrs(model, true)
	if err != nil {
		return err
	}
	if err := fireHook(model, hookSaving); err != nil {
		return err
	}
	if err := fireHook(model, hookUpdating); err != nil {
		return err
	}
	after, err := structAttrs(model, true)
	if err != nil {
		return err
	}
	for k, v := range after {
		if !reflect.DeepEqual(v, before[k]) {
			updates[k] = v
		}
	}
	return nil
}

// unprojected drops everything that would make a loaded model incomplete.
func (m Model[T]) unprojected() *Model[T] {
	c := m.clone()
	c.state.fields, c.state.with, c.state.fetch, c.state.order = nil, nil, nil, nil
	c.state.limit, c.state.start = -1, 0
	return c
}

func (m Model[T]) updateByID(ctx context.Context, id any, data map[string]any) (map[string]any, error) {
	if len(data) == 0 {
		vars := m.vars()
		vars["rid"] = m.recordID(id)
		return firstRow(m.queryMaps(ctx, m.unprojected().selectSQL("$rid", ""), vars))
	}
	q := surrealql.Update(m.recordID(id))
	if err := setAll(q, data); err != nil {
		return nil, err
	}
	sql, vars := m.finish(q)
	return firstRow(m.queryMaps(ctx, sql, vars))
}

func firstRow(rows []map[string]any, err error) (map[string]any, error) {
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return rows[0], nil
}

// finish completes an UPDATE or DELETE with the builder's WHERE clause, which
// always includes the soft delete scope.
func (m Model[T]) finish(q interface {
	Build() (string, map[string]any)
}) (string, map[string]any) {
	sql, vars := q.Build()
	for k, v := range m.vars() {
		vars[k] = v
	}
	return sql + m.whereSQL() + " RETURN AFTER", vars
}

// UpdateWhere updates every record matching the query and returns them. Hooks
// do not run.
func (m Model[T]) UpdateWhere(ctx context.Context, data map[string]any) ([]T, error) {
	if m.state.err != nil {
		return nil, m.state.err
	}
	updates := cloneMap(data)
	m.prepareUpdate(updates)
	if len(updates) == 0 {
		return nil, errors.New("surrealgoorm: UpdateWhere needs at least one column")
	}
	q := surrealql.Update(m.table)
	if err := setAll(q, updates); err != nil {
		return nil, err
	}
	sql, vars := m.finish(q)
	return m.queryAll(ctx, sql, vars)
}

func setAll(q *surrealql.UpdateQuery, data map[string]any) error {
	for k, v := range data {
		col, err := quoteColumn(k)
		if err != nil {
			return err
		}
		setUpdateField(q, col, v)
	}
	return nil
}

// setUpdateField sets a field on an UPDATE query, mapping nil values to the
// SurrealDB NONE keyword so they clear the stored value.
func setUpdateField(q *surrealql.UpdateQuery, k string, v any) {
	if v == nil {
		q.Set(k + " = NONE")
		return
	}
	q.Set(k+" = ?", v)
}

// mustQuote quotes a column that comes from a struct tag.
func mustQuote(name string) string {
	if col, err := quoteColumn(name); err == nil {
		return col
	}
	return "`" + name + "`"
}

// Delete removes a record, or sets deleted_at when the model has that field.
// It returns ErrNotFound when the record does not exist.
func (m Model[T]) Delete(ctx context.Context, id any) error {
	if m.state.err != nil {
		return m.state.err
	}
	var model *T
	if implements[T, DeletingHook]() {
		var err error
		if model, err = m.unprojected().FindOrFail(ctx, id); err != nil {
			return err
		}
		if err := fireHook(model, hookDeleting); err != nil {
			return err
		}
	}
	vars := m.vars()
	vars["rid"] = m.recordID(id)
	row, err := firstRow(m.queryMaps(ctx, m.deleteSQL("$rid", vars), vars))
	if err != nil {
		return err
	}
	if model == nil {
		model = new(T)
	}
	if err := mapToStruct(row, model); err != nil {
		return err
	}
	fireHook(model, hookDeleted)
	return nil
}

func (m Model[T]) deleteSQL(target string, vars map[string]any) string {
	if m.meta.softDelete {
		vars["now"] = time.Now().UTC()
		return "UPDATE " + target + " SET deleted_at = $now" + m.whereSQL() + " RETURN AFTER"
	}
	return "DELETE " + target + m.whereSQL() + " RETURN BEFORE"
}

// DeleteWhere deletes every record matching the query, softly when the model
// has a deleted_at field. Hooks do not run. Without conditions it deletes the
// whole table.
func (m Model[T]) DeleteWhere(ctx context.Context) error {
	if m.state.err != nil {
		return m.state.err
	}
	vars := m.vars()
	_, err := m.queryMaps(ctx, m.deleteSQL(m.table, vars), vars)
	return err
}

// ForceDelete permanently removes a record, bypassing soft deletes and hooks.
func (m Model[T]) ForceDelete(ctx context.Context, id any) error {
	_, err := m.queryMaps(ctx, "DELETE $rid", map[string]any{"rid": m.recordID(id)})
	return err
}

// Restore clears deleted_at on a soft-deleted record.
func (m Model[T]) Restore(ctx context.Context, id any) error {
	if !m.meta.softDelete {
		return fmt.Errorf("surrealgoorm: %s has no deleted_at field", reflect.TypeFor[T]())
	}
	_, err := m.queryMaps(ctx, "UPDATE $rid SET deleted_at = NONE", map[string]any{"rid": m.recordID(id)})
	return err
}

// Truncate permanently deletes every record in the table.
func (m Model[T]) Truncate(ctx context.Context) error {
	_, err := m.queryMaps(ctx, "DELETE "+m.table, nil)
	return err
}
