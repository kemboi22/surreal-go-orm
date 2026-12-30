# Querying

```go
adults, err := orm.Query[User](db).
	Where("age", ">=", 18).
	WhereEq("active", true).
	OrderByDesc("created_at").
	Limit(20).
	All(ctx)
```

Values are always sent as bound parameters.

## Queries are reusable

Each method returns a new query and leaves the original alone, so you can branch from a shared base:

```go
active := orm.Query[User](db).WhereEq("active", true)

admins, err := active.WhereEq("role", "admin").All(ctx)
recent, err := active.Latest().Limit(5).All(ctx) // no role filter here
```

This also means you must use the return value. `q.WhereEq("a", 1)` on its own line does nothing; write `q = q.WhereEq("a", 1)`.

## Getting results

| Method | Returns |
|--------|---------|
| `All(ctx)` | `[]T` |
| `First(ctx)` | `*T`, or nil when nothing matches |
| `FirstOrFail(ctx)` | `*T`, or `ErrNotFound` |
| `Find(ctx, id)`, `FindOrFail(ctx, id)` | one record by id |
| `FindMany(ctx, ids...)` | `[]T`, skipping missing ids |
| `Pluck[V](ctx, column)` | `[]V`, a single column |
| `Get(ctx)` | `*[]T`; the older form of `All` |

```go
emails, err := orm.Query[User](db).Pluck[string](ctx, "email")
```

## Filters

| Method | SurrealQL |
|--------|-----------|
| `Where(col, op, v)` | `col op v` |
| `WhereEq(col, v)`, `WhereNot(col, v)` | `col = v`, `col != v` |
| `WhereIn(col, vs)`, `WhereNotIn(col, vs)` | `col IN vs`, `col NOT IN vs` |
| `WhereBetween(col, low, high)` | `col >= low AND col <= high` |
| `WhereNull(col)`, `WhereNotNull(col)` | unset or null, and the opposite |
| `WhereContains(col, v)` | `col CONTAINS v` |
| `WhereContainsAny(col, vs...)` | `col CONTAINSANY vs` |
| `WhereRaw(sql, args...)` | your own condition, with `?` placeholders |

Reach into objects with a dot: `WhereEq("address.city", "Nairobi")`.

### OR and grouping

`AND` binds tighter than `OR`, as in SQL. Use a group to be explicit:

```go
// active = true AND (role = 'admin' OR role = 'owner')
q := orm.Query[User](db).
	WhereEq("active", true).
	WhereGroup(func(q *orm.Model[User]) *orm.Model[User] {
		return q.WhereEq("role", "admin").OrWhereEq("role", "owner")
	})
```

### Optional filters and scopes

```go
func Active(q *orm.Model[User]) *orm.Model[User] { return q.WhereEq("active", true) }
```

```go
users, err := orm.Query[User](db).
	Scope(Active).
	When(search != "", func(q *orm.Model[User]) *orm.Model[User] {
		return q.WhereRaw("string::contains(name, ?)", search)
	}).
	All(ctx)
```

## Ordering and limits

```go
q := orm.Query[User](db)
q.OrderBy("name")
q.OrderBy("name", "desc")
q.OrderByDesc("age")
q.Latest() // created_at, newest first
q.Oldest()
q.OrderByRaw("rand()")
q.Offset(20).Limit(10)
```

## Pagination

```go
page, err := orm.Query[User](db).OrderBy("name").Paginate(ctx, 2, 15)
// page.Data, page.Total, page.CurrentPage, page.LastPage, page.From, page.To
```

The page and the total arrive in one round trip.

## Large result sets

`Each` streams records in id order and holds one batch in memory at a time:

```go
for user, err := range orm.Query[User](db).WhereEq("active", true).Each(ctx, 500) {
	if err != nil {
		return err
	}
	fmt.Println(user.Name)
}
```

## Aggregates

```go
q := orm.Query[Order](db).WhereEq("status", "paid")
n, err := q.Count(ctx)
ok, err := q.Exists(ctx)
total, err := q.Sum(ctx, "amount") // also Avg, Min, Max
```

`Sum`, `Avg`, `Min` and `Max` return 0 when nothing matches.

## What is safe with user input

- **Values** are safe everywhere.
- **Column names** in `OrderBy`, `WhereEq` and the other named filters are validated. Anything that is not a plain field path returns an error.
- **Expressions** are passed through as written: `Select`, `OrderByRaw`, the SQL text of `WhereRaw`, and the column argument of `Where`. Never build these from user input.

## Debugging

```go
fmt.Println(orm.Query[User](db).WhereEq("name", "O'Brien").ToSQL())
// SELECT * FROM user WHERE deleted_at IS NONE AND name = 'O\'Brien'
```

`ToBuildSQL` returns the statement and its parameters separately. Mistakes made while building a query, such as an unknown relation, are returned by the method that runs it.
