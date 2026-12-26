package surrealgoorm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/surrealdb/surrealdb.go"
	"github.com/surrealdb/surrealdb.go/pkg/models"
)

// QueryBuilder is the non-generic-method subset of *Model[T].
type QueryBuilder[T any] interface {
	Select(columns ...string) *Model[T]
	Where(column, operator string, value any) *Model[T]
	WhereEq(column string, value any) *Model[T]
	WhereNotNull(column string) *Model[T]
	WhereNull(column string) *Model[T]
	WhereIn(column string, values []any) *Model[T]
	WhereContains(column string, value any) *Model[T]
	WhereContainsAny(column string, values ...any) *Model[T]
	OrderBy(column string, direction ...string) *Model[T]
	OrderByDesc(column string) *Model[T]
	Limit(limit int) *Model[T]
	WithNames(relations ...string) *Model[T]
	WithTrashed() *Model[T]
	OnlyTrashed() *Model[T]
	ToSQL() string
	ToBuildSQL() (string, map[string]any)
	First(ctx context.Context) (*T, error)
	Get(ctx context.Context) (*[]T, error)

	Create(ctx context.Context, data *T) (*T, error)
	CreateWithID(ctx context.Context, id any, data *T) (*T, error)
	CreateMany(ctx context.Context, data []T) ([]T, error)
	CreateFromMap(ctx context.Context, attrs map[string]any) (*T, error)
	Find(ctx context.Context, id any) (*T, error)
	FindOrFail(ctx context.Context, id any) (*T, error)
	FirstOrCreate(ctx context.Context, attrs map[string]any, values ...map[string]any) (*T, error)
	FirstOrNew(ctx context.Context, attrs map[string]any, values ...map[string]any) (*T, error)
	UpdateOrCreate(ctx context.Context, attrs map[string]any, values map[string]any) (*T, error)
	Save(ctx context.Context, model *T) (*T, error)
	Update(ctx context.Context, id any, data map[string]any) (*T, error)
	UpdateWhere(ctx context.Context, data map[string]any) ([]T, error)
	Increment(ctx context.Context, id any, column string, by int64) (*T, error)
	Decrement(ctx context.Context, id any, column string, by int64) (*T, error)
	WhereIncrement(ctx context.Context, column string, by int64) ([]T, error)
	WhereDecrement(ctx context.Context, column string, by int64) ([]T, error)
	Delete(ctx context.Context, id any) error
	DeleteWhere(ctx context.Context) error
	ForceDelete(ctx context.Context, id any) error
	Restore(ctx context.Context, id any) error
	Truncate(ctx context.Context) error

	Count(ctx context.Context) (int, error)
	Exists(ctx context.Context) (bool, error)
	Sum(ctx context.Context, column string) (float64, error)
	Avg(ctx context.Context, column string) (float64, error)
	Min(ctx context.Context, column string) (float64, error)
	Max(ctx context.Context, column string) (float64, error)
	Paginate(ctx context.Context, page, perPage int) (*Pagination[T], error)

	Relate(ctx context.Context, from models.RecordID, edge string, to models.RecordID, content map[string]any) (map[string]any, error)
}

type condition struct {
	sql string // values already appear as $pN
	or  bool   // joined to the previous condition with OR instead of AND
}

type trashMode int

const (
	trashDefault trashMode = iota
	trashWith
	trashOnly
)

type builderState struct {
	fields []string
	conds  []condition
	args   []any // args[i] is bound as $p(i+1)
	order  []string
	limit  int // -1 when unset
	start  int
	trash  trashMode
	with   []*relationMeta
	nested map[string][]string // relation field name -> relations to load on it
	fetch  []string
	err    error
}

// connProvider is implemented by *Model[T] so relationship helpers can
// recover the underlying connection (*surrealdb.DB, *surrealdb.Session or
// *surrealdb.Transaction) from any QueryBuilder value.
type connProvider interface {
	conn() any
}

// Model is a query builder for records of type T.
//
// Builders are immutable: every chained method returns a new builder and
// leaves the receiver untouched, so a partially built query can be stored,
// shared between goroutines and extended in different directions.
type Model[T any] struct {
	table  string
	client any
	meta   *modelMeta
	state  *builderState
}

// TableNamer lets a model choose its own table name.
type TableNamer interface {
	TableName() string
}

func newModel[T any](client any, table string) *Model[T] {
	return &Model[T]{
		table:  table,
		client: client,
		meta:   reflectMeta(reflect.TypeFor[T]()),
		state:  &builderState{limit: -1},
	}
}

func (m Model[T]) conn() any { return m.client }

// Query starts a query for T. The table may be omitted, in which case it comes
// from T's TableName method or, failing that, the snake_case type name
// (BlogPost -> blog_post).
func Query[T any](db *surrealdb.DB, table ...string) *Model[T] {
	return newModel[T](db, tableFor[T](table))
}

// QuerySession is Query on a dedicated session.
func QuerySession[T any](s *surrealdb.Session, table ...string) *Model[T] {
	return newModel[T](s, tableFor[T](table))
}

func tableFor[T any](explicit []string) string {
	if len(explicit) > 0 {
		return explicit[0]
	}
	if n, ok := any(new(T)).(TableNamer); ok {
		return n.TableName()
	}
	name, _, _ := strings.Cut(reflect.TypeFor[T]().Name(), "[")
	return snakeCase(name)
}

func snakeCase(s string) string {
	upper := func(i int) bool { return s[i] >= 'A' && s[i] <= 'Z' }
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if !upper(i) {
			b.WriteByte(s[i])
			continue
		}
		if i > 0 && (!upper(i-1) || (i+1 < len(s) && !upper(i+1))) && s[i-1] != '_' {
			b.WriteByte('_')
		}
		b.WriteByte(s[i] + 'a' - 'A')
	}
	return b.String()
}

// clone copies the builder. Clipping the slices forces the next append to
// reallocate, so clones never write into each other's backing arrays.
func (m *Model[T]) clone() *Model[T] {
	s := *m.state
	s.fields = slices.Clip(s.fields)
	s.conds = slices.Clip(s.conds)
	s.args = slices.Clip(s.args)
	s.order = slices.Clip(s.order)
	s.with = slices.Clip(s.with)
	s.fetch = slices.Clip(s.fetch)
	c := *m
	c.state = &s
	return &c
}

func (m *Model[T]) fail(err error) *Model[T] {
	if m.state.err == nil {
		m.state.err = err
	}
	return m
}

// bind registers a value and returns its placeholder. It mutates m, so it may
// only be called on a fresh clone.
func (m *Model[T]) bind(v any) string {
	m.state.args = append(m.state.args, v)
	return "$p" + strconv.Itoa(len(m.state.args))
}

func (m *Model[T]) vars() map[string]any {
	vars := make(map[string]any, len(m.state.args)+2)
	for i, v := range m.state.args {
		vars["p"+strconv.Itoa(i+1)] = v
	}
	return vars
}

// Select limits the returned columns. Expressions such as "count() AS total"
// are allowed, so never pass untrusted input. Keep "id" and any foreign key in
// the list when eager loading relations.
func (m Model[T]) Select(columns ...string) *Model[T] {
	c := m.clone()
	c.state.fields = append(c.state.fields, columns...)
	return c
}

// OrderBy adds an ORDER BY clause, ascending unless the direction is "DESC".
// The column must be a plain field path, which makes it safe to pass a
// client-supplied sort key; use OrderByRaw for expressions.
func (m Model[T]) OrderBy(column string, direction ...string) *Model[T] {
	c := m.clone()
	col, err := quoteColumn(column)
	if err != nil {
		return c.fail(err)
	}
	if len(direction) > 0 {
		switch strings.ToUpper(strings.TrimSpace(direction[0])) {
		case "DESC":
			col += " DESC"
		case "", "ASC":
		default:
			return c.fail(fmt.Errorf("surrealgoorm: invalid sort direction %q", direction[0]))
		}
	}
	c.state.order = append(c.state.order, col)
	return c
}

// OrderByDesc adds an ORDER BY <column> DESC clause.
func (m Model[T]) OrderByDesc(column string) *Model[T] { return m.OrderBy(column, "DESC") }

// OrderByRaw adds a raw ORDER BY expression, e.g. "rand()".
func (m Model[T]) OrderByRaw(expr string) *Model[T] {
	c := m.clone()
	c.state.order = append(c.state.order, expr)
	return c
}

// Latest orders by created_at, newest first.
func (m Model[T]) Latest() *Model[T] { return m.OrderByDesc("created_at") }

// Oldest orders by created_at, oldest first.
func (m Model[T]) Oldest() *Model[T] { return m.OrderBy("created_at") }

func (m Model[T]) Limit(limit int) *Model[T] {
	c := m.clone()
	c.state.limit = max(limit, 0)
	return c
}

// Offset skips the first n records.
func (m Model[T]) Offset(n int) *Model[T] {
	c := m.clone()
	c.state.start = max(n, 0)
	return c
}

// Scope applies reusable query fragments:
//
//	func Active(q *orm.Model[User]) *orm.Model[User] { return q.WhereEq("active", true) }
//
//	orm.Query[User](db).Scope(Active).All(ctx)
func (m Model[T]) Scope(scopes ...func(*Model[T]) *Model[T]) *Model[T] {
	q := m.clone()
	for _, scope := range scopes {
		q = scope(q)
	}
	return q
}

// When applies fn only if cond is true, keeping conditional filters in the
// chain.
func (m Model[T]) When(cond bool, fn func(*Model[T]) *Model[T]) *Model[T] {
	if !cond {
		return m.clone()
	}
	return fn(m.clone())
}

// WithNames eager loads relations by Go or json field name. Dots load nested
// relations: WithNames("Posts.Comments").
func (m Model[T]) WithNames(relations ...string) *Model[T] {
	c := m.clone()
	for _, path := range relations {
		name, rest, _ := strings.Cut(path, ".")
		rel, err := c.meta.relationByName(name)
		if err != nil {
			return c.fail(err)
		}
		if rest != "" {
			if err := checkRelationPath(rel, rest); err != nil {
				return c.fail(err)
			}
		}
		c.addRelation(rel, rest)
	}
	return c
}

// With eager loads the relation whose field has type R (e.g. With[[]Post]()
// for a Posts []Post field).
func (m *Model[T]) With[R any]() *Model[T] {
	c := m.clone()
	rel, err := c.meta.relationByType(reflect.TypeFor[R]())
	if err != nil {
		return c.fail(err)
	}
	return c.addRelation(rel, "")
}

// WithField eager loads a relation by Go field name or json name, verifying
// that the field type is R.
func (m *Model[T]) WithField[R any](name string) *Model[T] {
	c := m.clone()
	rel, err := c.meta.relationByName(name)
	if err != nil {
		return c.fail(err)
	}
	if rel.fieldType != reflect.TypeFor[R]() {
		return c.fail(fmt.Errorf("surrealgoorm: relation %q has type %s, not %s", name, rel.fieldType, reflect.TypeFor[R]()))
	}
	return c.addRelation(rel, "")
}

func (m *Model[T]) addRelation(rel *relationMeta, nested string) *Model[T] {
	if err := rel.validate(); err != nil {
		return m.fail(err)
	}
	if !slices.Contains(m.state.with, rel) {
		m.state.with = append(m.state.with, rel)
	}
	if rel.kind == relFetch {
		path := rel.jsonName
		if nested != "" {
			path += "." + fetchPath(rel, nested)
		}
		if !slices.Contains(m.state.fetch, path) {
			m.state.fetch = append(m.state.fetch, path)
		}
		return m
	}
	if nested != "" {
		all := make(map[string][]string, len(m.state.nested)+1)
		for k, v := range m.state.nested {
			all[k] = v
		}
		all[rel.fieldName] = append(slices.Clone(all[rel.fieldName]), nested)
		m.state.nested = all
	}
	return m
}

// checkRelationPath validates a dotted relation path below rel up front, so a
// typo is reported even when the parent query returns nothing.
func checkRelationPath(rel *relationMeta, path string) error {
	name, rest, _ := strings.Cut(path, ".")
	child, err := reflectMeta(rel.elemType).relationByName(name)
	if err != nil {
		return err
	}
	if err := child.validate(); err != nil {
		return err
	}
	if (rel.kind == relFetch) != (child.kind == relFetch) {
		return fmt.Errorf("surrealgoorm: cannot nest %q under %q: fetch relations only nest with other fetch relations", child.fieldName, rel.fieldName)
	}
	if rest == "" {
		return nil
	}
	return checkRelationPath(child, rest)
}

func fetchPath(rel *relationMeta, path string) string {
	name, rest, _ := strings.Cut(path, ".")
	child, _ := reflectMeta(rel.elemType).relationByName(name)
	if rest == "" {
		return child.jsonName
	}
	return child.jsonName + "." + fetchPath(child, rest)
}

// whereSQL renders the WHERE clause, with a leading space, including the soft
// delete scope. User conditions are parenthesised when they contain OR so they
// can never escape the scope.
func (m *Model[T]) whereSQL() string {
	var b strings.Builder
	hasOr := false
	for i, c := range m.state.conds {
		if i > 0 {
			if c.or {
				hasOr = true
				b.WriteString(" OR ")
			} else {
				b.WriteString(" AND ")
			}
		}
		b.WriteString(c.sql)
	}
	scope := ""
	if m.meta.softDelete {
		switch m.state.trash {
		case trashDefault:
			scope = "deleted_at IS NONE"
		case trashOnly:
			scope = "deleted_at IS NOT NONE"
		}
	}
	switch {
	case b.Len() == 0 && scope == "":
		return ""
	case b.Len() == 0:
		return " WHERE " + scope
	case scope == "":
		return " WHERE " + b.String()
	case hasOr:
		return " WHERE " + scope + " AND (" + b.String() + ")"
	}
	return " WHERE " + scope + " AND " + b.String()
}

// selectSQL renders a SELECT. projection overrides the selected columns.
func (m *Model[T]) selectSQL(target, projection string) string {
	if projection == "" {
		projection = "*"
		if len(m.state.fields) > 0 {
			projection = strings.Join(m.state.fields, ", ")
		}
	}
	var b strings.Builder
	b.WriteString("SELECT " + projection + " FROM " + target + m.whereSQL())
	if len(m.state.order) > 0 {
		b.WriteString(" ORDER BY " + strings.Join(m.state.order, ", "))
	}
	if m.state.limit >= 0 {
		b.WriteString(" LIMIT " + strconv.Itoa(m.state.limit))
	}
	if m.state.start > 0 {
		b.WriteString(" START " + strconv.Itoa(m.state.start))
	}
	if len(m.state.fetch) > 0 && !strings.HasPrefix(projection, "VALUE ") {
		b.WriteString(" FETCH " + strings.Join(m.state.fetch, ", "))
	}
	return b.String()
}

// ToBuildSQL returns the SELECT statement and its bound parameters.
func (m Model[T]) ToBuildSQL() (string, map[string]any) {
	return m.selectSQL(m.table, ""), m.vars()
}

// ToSQL returns the SELECT statement with parameters inlined. It is meant for
// debugging; run queries through the builder so values stay parameterised.
func (m Model[T]) ToSQL() string {
	sql, vars := m.ToBuildSQL()
	pairs := make([]string, 0, len(vars)*2)
	// Longest names first, so $p12 is not replaced as $p1.
	for i := len(m.state.args); i > 0; i-- {
		pairs = append(pairs, "$p"+strconv.Itoa(i), formatValue(m.state.args[i-1]))
	}
	return strings.NewReplacer(pairs...).Replace(sql)
}

// All runs the query and returns every matching record.
func (m Model[T]) All(ctx context.Context) ([]T, error) {
	if m.state.err != nil {
		return nil, m.state.err
	}
	sql, vars := m.ToBuildSQL()
	return m.load(ctx, sql, vars)
}

// Get is All returning a pointer to the slice.
func (m Model[T]) Get(ctx context.Context) (*[]T, error) {
	rows, err := m.All(ctx)
	if err != nil {
		return nil, err
	}
	return &rows, nil
}

// First returns the first matching record, or nil when there is none.
func (m Model[T]) First(ctx context.Context) (*T, error) {
	rows, err := m.Limit(1).All(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// FirstOrFail is First returning ErrNotFound when nothing matches.
func (m Model[T]) FirstOrFail(ctx context.Context) (*T, error) {
	return orFail(m.First(ctx))
}

func orFail[T any](v *T, err error) (*T, error) {
	if err == nil && v == nil {
		return nil, ErrNotFound
	}
	return v, err
}

// load runs a SELECT and hydrates the requested relations.
func (m Model[T]) load(ctx context.Context, sql string, vars map[string]any) ([]T, error) {
	rows, err := m.queryAll(ctx, sql, vars)
	if err != nil {
		return nil, err
	}
	return rows, m.eagerLoad(ctx, rows)
}

// recordID converts any accepted id form into a record id on this table.
func (m Model[T]) recordID(id any) models.RecordID { return toRecordID(m.table, id) }

// run dispatches a query to the underlying SurrealDB client. The same Model
// can be backed by a *surrealdb.DB, *surrealdb.Session or
// *surrealdb.Transaction, which enables the ORM to run inside transactions.
func run[R any](ctx context.Context, client any, sql string, vars map[string]any) ([]surrealdb.QueryResult[R], error) {
	var res *[]surrealdb.QueryResult[R]
	var err error
	vars = encodeVars(vars)
	switch c := client.(type) {
	case *surrealdb.DB:
		if c == nil {
			return nil, errNoConnection
		}
		res, err = surrealdb.Query[R](ctx, c, sql, vars)
	case *surrealdb.Session:
		res, err = surrealdb.Query[R](ctx, c, sql, vars)
	case *surrealdb.Transaction:
		res, err = surrealdb.Query[R](ctx, c, sql, vars)
	default:
		return nil, fmt.Errorf("surrealgoorm: unsupported client type %T", client)
	}
	if err != nil || res == nil {
		return nil, err
	}
	return *res, nil
}

var errNoConnection = errors.New("surrealgoorm: no database connection")

func runQuery(ctx context.Context, client any, sql string, vars map[string]any) ([]surrealdb.QueryResult[[]map[string]any], error) {
	return run[[]map[string]any](ctx, client, sql, vars)
}

func (m Model[T]) queryMaps(ctx context.Context, sql string, vars map[string]any) ([]map[string]any, error) {
	res, err := runQuery(ctx, m.client, sql, vars)
	if err != nil || len(res) == 0 {
		return nil, err
	}
	return res[0].Result, nil
}

func (m Model[T]) queryAll(ctx context.Context, sql string, vars map[string]any) ([]T, error) {
	records, err := m.queryMaps(ctx, sql, vars)
	if err != nil {
		return nil, err
	}
	return decodeRows[T](records)
}

func decodeRows[T any](records []map[string]any) ([]T, error) {
	out := make([]T, len(records))
	for i, rec := range records {
		if err := mapToStruct(rec, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (m Model[T]) filterAttrs(attrs map[string]any) map[string]any {
	keep := func(k string) bool { return !m.meta.guarded[k] }
	if len(m.meta.fillable) > 0 {
		keep = func(k string) bool { return m.meta.fillable[k] }
	}
	filtered := make(map[string]any, len(attrs))
	for k, v := range attrs {
		if keep(k) {
			filtered[k] = v
		}
	}
	return filtered
}

func (m Model[T]) whereMap(attrs map[string]any) *Model[T] {
	q := m.clone()
	for k, v := range attrs {
		if v == nil {
			q = q.WhereNull(k)
			continue
		}
		q = q.WhereEq(k, v)
	}
	return q
}
