# Creating, updating, deleting

## Create

```go
u, err := orm.Query[User](db).Create(ctx, &User{Name: "Alice"})
u, err = orm.Query[User](db).CreateWithID(ctx, "alice", &User{Name: "Alice"})
users, err := orm.Query[User](db).CreateMany(ctx, []User{{Name: "Bob"}, {Name: "Carol"}})
u, err = orm.Query[User](db).CreateFromMap(ctx, map[string]any{"name": "Dave"})
```

The struct you pass is filled in with the stored record. `CreateMany` sends one statement for the whole slice. `Create` ignores an id set on the struct.

## Update

```go
// Change some columns. nil clears a column.
u, err := orm.Query[User](db).Update(ctx, id, map[string]any{"name": "Alicia", "nickname": nil})

// Write a whole model back. Creates it if it has no id.
u.Name = "Alice"
u, err = orm.Query[User](db).Save(ctx, u)

// Change every matching record.
changed, err := orm.Query[User](db).
	Where("age", "<", 18).
	UpdateWhere(ctx, map[string]any{"minor": true})
```

`Save` writes every field, so it can overwrite a change made since you loaded the record. Prefer `Update` when you only mean to change a few columns.

### Counters

`Increment` and `Decrement` run inside the database, so concurrent calls never lose an update:

```go
u, err := orm.Query[User](db).Increment(ctx, id, "credits", 5)
users, err := orm.Query[User](db).WhereEq("plan", "pro").WhereIncrement(ctx, "credits", 10)
```

## Create or update

| Method | Behaviour | Atomic |
|--------|-----------|--------|
| `Upsert(ctx, id, model)` | Creates or updates the record with this id | Yes |
| `UpdateOrCreate(ctx, match, values)` | Finds by columns, then updates or creates | No |
| `FirstOrCreate(ctx, match, values)` | Finds by columns, or creates | No |
| `FirstOrNew(ctx, match, values)` | Finds by columns, or returns an unsaved model | n/a |

The ones that are not atomic read first and write second. Back them with a unique index so that two simultaneous calls cannot create duplicates.

## Delete

```go
q := orm.Query[User](db)
err := q.Delete(ctx, id)                             // soft when the model has deleted_at
err = q.Where("last_seen", "<", cutoff).DeleteWhere(ctx) // every match
err = q.ForceDelete(ctx, id)                         // always permanent
err = q.Truncate(ctx)                                // the whole table, permanently
```

`DeleteWhere` without a filter deletes everything in the table.

## Missing records

`Update`, `Save`, `Delete`, `Increment` and `Decrement` return `orm.ErrNotFound` when the record does not exist or is soft-deleted:

```go
if errors.Is(err, orm.ErrNotFound) {
	// respond with 404
}
```
