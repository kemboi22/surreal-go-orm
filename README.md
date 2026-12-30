# surreal-go-orm

An Eloquent-style ORM for [SurrealDB](https://surrealdb.com/) in Go, built on the official client. Plain structs, a fluent type-safe query builder, and relations that load without N+1 queries.

```go
import orm "github.com/kemboi22/surreal-go-orm"

type User struct {
	ID        string    `json:"id,omitempty"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
	Posts     []Post    `json:"posts,omitempty" orm:"has_many,table:post,fk:author_id"`
}

// Create
user, err := orm.Query[User](db).Create(ctx, &User{Name: "Alice", Email: "alice@example.com"})

// Query, with each user's posts
users, err := orm.Query[User](db).
	Where("created_at", ">", lastWeek).
	OrderBy("name").
	WithNames("Posts").
	All(ctx)

// Update and delete
user, err = orm.Query[User](db).Update(ctx, user.ID, map[string]any{"name": "Alicia"})
err = orm.Query[User](db).Delete(ctx, user.ID)
```

## Install

```bash
go get github.com/kemboi22/surreal-go-orm
```

Requires Go 1.27 or newer. Tested against SurrealDB 4.1.

## Features

- Immutable query builder with bound parameters, grouping, scopes and streaming
- Create, update, upsert, bulk insert and atomic counters
- Timestamps, soft deletes, lifecycle hooks and mass assignment rules
- Eager loading for has-many, has-one, belongs-to, graph edges and record links, including nested relations
- Schema builder, and `.surql` file migrations with rollback (`make migrate-up`)
- Transactions, and raw SurrealQL when you need it

## Documentation

Start with [Getting started](docs/getting-started.md), or browse the [full documentation](docs/README.md). Moving from an earlier version? Read [Upgrading](docs/upgrading.md) first.

## Running the tests

```bash
go test ./...
```

The integration tests need a SurrealDB server with a `test` namespace and database. They create and drop their own tables, so point them at a disposable server:

```bash
SURREALDB_INTEGRATION=1 SURREALDB_URL=ws://localhost:8000/rpc go test ./...
```

`SURREALDB_USER`, `SURREALDB_PASS`, `SURREALDB_NS` and `SURREALDB_DB` override the defaults (`root`, `root`, `test`, `test`).
