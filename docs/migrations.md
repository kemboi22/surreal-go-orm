# Schema and migrations

## Define a table

```go
schema := orm.Schema{Db: db}

err := schema.CreateTable(ctx, "user", func(t *orm.Table) {
	t.String("name")
	t.String("email").Unique().Assert("string::is_email($value)")
	t.Int("age").Default(18)
	t.String("nickname").Nullable()
	t.ArrayOf("tags", "string").Default([]string{})
	t.Timestamps()
	t.SoftDeletes()
})
```

`CreateTable` runs in one transaction and skips anything that already exists, so it is safe to repeat. To change a table later, use `AlterTable`, which replaces the definitions you list and leaves the rest alone:

```go
err := schema.AlterTable(ctx, "user", func(t *orm.Table) {
	t.String("phone").Nullable()
	t.Index("name", "age")
})
```

Also available: `DropTable`, `DropColumn`, `DropIndex`, and `Exec` for anything else.

## Columns

| Method | Type |
|--------|------|
| `String` `Int` `Float` `Decimal` `Number` `Bool` | scalars |
| `Datetime` `Duration` `UUID` `Bytes` `Regex` | scalars |
| `Array(name)`, `ArrayOf(name, type)` | `array`, `array<type>` |
| `Object(name)` | `object` |
| `Record(name, table)` | `record<table>` |
| `Geometry(name, kind)` | `geometry<kind>` |
| `Column(name, type)` | any SurrealDB type |
| `Timestamps()`, `SoftDeletes()` | the columns the ORM maintains |

| Modifier | Effect |
|----------|--------|
| `.Nullable()` | The value may be left out |
| `.Default(v)`, `.DefaultRaw(expr)` | Default value, or expression such as `time::now()` |
| `.Unique()`, `.Index()` | Index on this column |
| `.Assert(expr)` | Validation; `$value` is the incoming value |
| `.ReadOnly()` | Cannot change after creation |

## Table options

```go
t.UniqueIndex("team", "slug")          // several columns
t.VectorIndex("embedding", 384, "COSINE")
t.Edge("user", "post")                 // a graph edge table
t.Schemaless()                         // accept undeclared fields
t.Raw("DEFINE EVENT ...")              // anything else
```

## Migrations

Migrations are plain SurrealQL files, created and run with the `surrealorm` command.

### Set up

Add the command to your project as a Go tool:

```bash
go get -tool github.com/kemboi22/surreal-go-orm/cmd/surrealorm
```

Put your connection settings in a `.env` file, and keep it out of git:

```bash
SURREALDB_URL=ws://localhost:8000
SURREALDB_NS=app
SURREALDB_DB=app
SURREALDB_USER=root
SURREALDB_PASS=root
```

Then add these targets to your `Makefile`. Recipe lines must start with a tab:

```make
-include .env
export

migrate-init:
	go tool surrealorm init
migrate-create:
	go tool surrealorm create "$(name)"
migrate-up:
	go tool surrealorm up
migrate-down:
	go tool surrealorm down
migrate-status:
	go tool surrealorm status
migrate-unlock:
	go tool surrealorm unlock
```

### Everyday use

```bash
make migrate-init                      # once: create the namespace and database
make migrate-create name=create_user   # write a new pair of files
make migrate-up                        # run everything pending
make migrate-status                    # see what has run
make migrate-down                      # undo the latest batch
```

`migrate-create` writes two files into `migrations/`:

```
migrations/20260102150405_create_user.up.surql
migrations/20260102150405_create_user.down.surql
```

Edit them, then run `make migrate-up`. Names in these forms start with useful content; anything else starts empty:

| Name | Starts with |
|------|-------------|
| `create_user` | `DEFINE TABLE user` and its `REMOVE TABLE` |
| `add_phone_to_user` | `DEFINE FIELD phone ON user` and its `REMOVE FIELD` |

### How they run

- Files run in name order, so the timestamp decides. Applied names are recorded in a `migrations` table.
- Each file runs in a transaction with its record. If any statement fails, nothing in that file is kept, and `up` stops there.
- Everything applied by one `up` is a batch, and `down` undoes the latest batch.
- A lock stops two runs overlapping. If a run is killed and leaves the lock behind, use `make migrate-unlock`.
- Do not edit a file that has already been applied. Create a new migration instead.

Do not write `BEGIN` or `COMMIT` in a file. For the rare statement that cannot run in a transaction, put this on its own line in the file:

```sql
-- migrate:no-transaction
```

### Running migrations from your program

Compile the files into your binary and apply them with the `migrator` package:

```go
//go:embed migrations/*.surql
var files embed.FS

func migrate(ctx context.Context, db *surrealdb.DB) error {
	dir, err := fs.Sub(files, "migrations")
	if err != nil {
		return err
	}
	list, err := migrator.Load(dir)
	if err != nil {
		return err
	}
	_, err = migrator.New(db, list...).Up(ctx)
	return err
}
```

`Rollback`, `Status` and `Unlock` are available too. If another process is already migrating, `Up` returns `migrator.ErrLocked`.

### Migrations in Go

When a change needs program logic, implement `orm.Migration`:

```go
type CreateUsers struct{}

func (CreateUsers) Name() string { return "20260102150405_create_user" }

func (CreateUsers) Up(ctx context.Context, s orm.Schema) error {
	return s.CreateTable(ctx, "user", func(t *orm.Table) {
		t.String("name")
		t.Timestamps()
	})
}

func (CreateUsers) Down(ctx context.Context, s orm.Schema) error {
	return s.DropTable(ctx, "user")
}
```

Pass them to `migrator.New`, which runs migrations in the order given. The command only sees `.surql` files, so run Go migrations from your program. They are not wrapped in a transaction: one that fails halfway runs again next time.

The older `AutoMigrator` runs every migration on every call and keeps no record.
