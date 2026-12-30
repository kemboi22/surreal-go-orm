# Upgrading

This release fixes several bugs, and some of the fixes change behaviour. Check your code for the points below.

## Check these first

**Queries no longer change in place.** Each method returns a new query. Code that ignored the return value used to work and now silently loses the filter:

```go
q := orm.Query[User](db)
if onlyActive {
	q = q.WhereEq("active", true) // was: q.WhereEq("active", true)
}
```

This matters most in front of `UpdateWhere` and `DeleteWhere`, where a lost filter affects the whole table.

**`CreateTable` now creates the table.** It used to build the definition and discard it. If you run `table.Build()` yourself afterwards, remove that step, because the table will already exist.

## Other changes

- `UpdateWhere`, `DeleteWhere` and the increment methods skip soft-deleted records. Add `WithTrashed()` to include them.
- `Save` clears columns whose pointer field is nil, always updates `updated_at`, and runs hooks on the model you passed. It never writes `deleted_at`.
- `Save` updates the struct you pass and returns that same pointer.
- `Increment` and `Decrement` return `ErrNotFound` for a missing record instead of nil.
- `CreateMany` runs hooks for each record.
- `WhereNull` also matches fields that are not set.
- `OrderBy` and the named filters reject anything that is not a plain field path. Use `OrderByRaw` or `WhereRaw` for expressions.
- Text ids with a numeric key, such as `"user:42"`, now mean the integer key, as in SurrealQL. Write `"user:⟨42⟩"` for a string key.
- `time.Duration` fields are stored as SurrealDB durations, not integers. Existing integer values are still readable, but a column typed `int` must become `duration`.
- `CreateFromMap` and similar methods return an error for a value of the wrong type instead of ignoring it.
- `Bool` columns are declared as `bool`, and nullable columns with a default are declared as `option<...>`.

## Fixed

- Models with timestamps can be saved on SurrealDB 4.
- `Avg` works. It called a function that does not exist.
- `belongs_to` relations load when the foreign key is stored as text.
- An `OR` condition can no longer bring back soft-deleted records.
- Records whose ids need escaping, such as UUIDs and emails, can be found by their `ID` string.
