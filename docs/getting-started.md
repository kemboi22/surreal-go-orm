# Getting started

You need Go 1.27 or newer (the API uses generic methods) and a SurrealDB server. The ORM is tested against SurrealDB 4.1.

## Install

```bash
go get github.com/kemboi22/surreal-go-orm
```

For local development, start a throwaway in-memory server:

```bash
docker run --rm -p 8000:8000 surrealdb/surrealdb:latest start --user root --pass root memory
```

## A complete program

```go
package main

import (
	"context"
	"fmt"
	"log"
	"time"

	orm "github.com/kemboi22/surreal-go-orm"
	"github.com/surrealdb/surrealdb.go"
)

type User struct {
	ID        string    `json:"id,omitempty"`
	Name      string    `json:"name"`
	Email     string    `json:"email"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	db, err := surrealdb.FromEndpointURLString(ctx, "ws://localhost:8000")
	if err != nil {
		return err
	}
	defer db.Close(ctx)

	if _, err := db.SignIn(ctx, surrealdb.Auth{Username: "root", Password: "root"}); err != nil {
		return err
	}
	if err := orm.Exec(ctx, db, "DEFINE NAMESPACE IF NOT EXISTS app; USE NS app; DEFINE DATABASE IF NOT EXISTS app;", nil); err != nil {
		return err
	}
	if err := db.Use(ctx, "app", "app"); err != nil {
		return err
	}

	// Create the table.
	schema := orm.Schema{Db: db}
	err = schema.CreateTable(ctx, "user", func(t *orm.Table) {
		t.String("name")
		t.String("email").Unique()
		t.Timestamps()
	})
	if err != nil {
		return err
	}

	// Insert a record. The id and timestamps are filled in for you.
	alice, err := orm.Query[User](db).Create(ctx, &User{Name: "Alice", Email: "alice@example.com"})
	if err != nil {
		return err
	}
	fmt.Println("created", alice.ID)

	// Read it back.
	users, err := orm.Query[User](db).WhereEq("name", "Alice").All(ctx)
	if err != nil {
		return err
	}
	fmt.Println("found", len(users))
	return nil
}
```

`Query[User](db)` uses the table `user`, derived from the type name. See [Models](models.md#table-names) to change it.

Next: [Models](models.md) or [Querying](querying.md).
