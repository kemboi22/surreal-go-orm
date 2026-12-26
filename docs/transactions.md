# Transactions and raw queries

## Transactions

`Transact` commits when the function returns nil, and rolls back when it returns an error or panics:

```go
err := orm.Transact(ctx, db, func(tx *orm.Transaction) error {
	user, err := tx.Query[User]().Create(ctx, &User{Name: "Alice"})
	if err != nil {
		return err
	}
	_, err = tx.Query[Post]().Create(ctx, &Post{Title: "Hello", AuthorID: user.ID})
	return err
})
```

Use `tx.Query` inside the function. A query built from `db` runs outside the transaction.

Transactions need a WebSocket connection (`ws://` or `wss://`) and SurrealDB 3 or newer.

For manual control, use `Begin`:

```go
tx, err := orm.Begin(ctx, db)
if err != nil {
	return err
}
defer tx.Cancel(ctx) // does nothing after Commit

if _, err := tx.Query[User]().Create(ctx, &User{Name: "Alice"}); err != nil {
	return err
}
return tx.Commit(ctx)
```

## Raw SurrealQL

`Raw` decodes each statement's result into the type you name, and fails if any statement fails:

```go
type Stat struct {
	Role  string `json:"role"`
	Total int    `json:"total"`
}

results, err := orm.Raw[[]Stat](ctx, db,
	"SELECT role, count() AS total FROM user WHERE age > $age GROUP BY role",
	map[string]any{"age": 18})
if err != nil {
	return err
}
stats := (*results)[0].Result
```

`Exec` is for statements with no result you need:

```go
err := orm.Exec(ctx, db, "DEFINE ANALYZER IF NOT EXISTS simple TOKENIZERS blank FILTERS lowercase", nil)
```

`Raw` uses the SurrealDB client's own decoder, so declare record ids as `models.RecordID` rather than `string`. `time.Time` and `time.Duration` parameters are converted for you.

## Sessions

To run queries on a dedicated session, start from `QuerySession`:

```go
users, err := orm.QuerySession[User](session).All(ctx)
```
