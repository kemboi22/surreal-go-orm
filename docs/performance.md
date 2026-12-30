# Performance

Network round trips cost far more than anything the ORM does in memory, so start there.

## Round trips

| Operation | Round trips |
|-----------|-------------|
| `Find`, `All`, `Create`, `CreateMany`, `Upsert`, `Save` | 1 |
| `Paginate` | 1, including the total |
| `Update`, `Delete` | 1, or 2 when the model has a before hook for that operation |
| Each loaded relation | 1 extra, regardless of the number of parents |
| `FirstOrCreate`, `UpdateOrCreate` | 2 |

## Tips

- **Load relations with `WithNames` or `With`**, not with a query inside a loop.
- **Insert in bulk** with `CreateMany`.
- **Index what you filter and sort by**, including foreign keys used by `has_many`.
- **Use `Exists`** rather than `Count` to check for a match. It stops at the first one.
- **Use `Pluck` or `Select`** when you need a few columns of a wide record.
- **Use `Each`** for exports and jobs. It continues from the last id, so late batches cost the same as early ones, while `Offset` gets slower with depth.
- **Share queries freely.** They are immutable, so a base query can be a package variable used by many goroutines.

## Mapping cost

Struct layouts are analysed once per type and cached. Decoding an eight-column record takes around 2 µs and 7 allocations on a desktop CPU. To measure on your own machine:

```bash
go test -run xxx -bench Record .
```

## Seeing the query plan

```go
sql, vars := orm.Query[User](db).WhereEq("email", "a@example.com").ToBuildSQL()
plan, err := orm.Raw[any](ctx, db, "EXPLAIN "+sql, vars)
```

Look for `IndexScan`. A `TableScan` on a large table usually means a missing index.
