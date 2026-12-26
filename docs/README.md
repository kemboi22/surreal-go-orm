# Documentation

An Eloquent-style ORM for SurrealDB in Go: plain structs, a fluent and type-safe query builder, and relations that load without N+1 queries.

| Page | What it covers |
|------|----------------|
| [Getting started](getting-started.md) | Install, connect, create your first records |
| [Models](models.md) | Struct tags, ids, timestamps, soft deletes, hooks, mass assignment |
| [Querying](querying.md) | Filters, ordering, pagination, aggregates, streaming |
| [Creating, updating, deleting](writing.md) | Every write method and when to use it |
| [Relationships](relationships.md) | has-many, belongs-to, graph edges, record links, eager loading |
| [Schema and migrations](migrations.md) | Defining tables, indexes, running and rolling back migrations |
| [Transactions and raw queries](transactions.md) | Atomic work and the SurrealQL escape hatch |
| [Performance](performance.md) | What costs a round trip and how to keep queries fast |
| [Upgrading](upgrading.md) | Behaviour changes to check in existing code |

The examples import the package as `orm`:

```go
import orm "github.com/kemboi22/surreal-go-orm"
```

They also assume a `ctx context.Context` and a connected `db *surrealdb.DB`.
