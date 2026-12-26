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

A migration has a unique name, an `Up` and a `Down`:

```go
type CreateUsers struct{}

func (CreateUsers) Name() string { return "001_create_users" }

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

Run them with the `migrator` package, which records what has been applied in a `migrations` table:

```go
m := migrator.New(db, CreateUsers{}, CreatePosts{})

ran, err := m.Up(ctx)            // apply everything pending, in order
reverted, err := m.Rollback(ctx) // undo the latest batch
status, err := m.Status(ctx)     // list every migration
```

`Up` stops at the first failure. That migration is not recorded, so it runs again next time; the schema helpers are safe to repeat, but check any raw statements. There is no lock, so run migrations from one process, such as a deploy step.

The older `AutoMigrator` runs every migration on every call and keeps no record.
