# Relationships

Declare a relation as a struct field, then ask for it when you query. Relations are never loaded, or written, unless you ask.

```go
type User struct {
	ID    string `json:"id,omitempty"`
	Name  string `json:"name"`
	Posts []Post `json:"posts,omitempty" orm:"has_many,table:post,fk:author_id"`
	Likes []Post `json:"likes,omitempty" orm:"graph,edge:likes,table:post"`
}

type Post struct {
	ID       string `json:"id,omitempty"`
	Title    string `json:"title"`
	AuthorID string `json:"author_id" orm:"link"`
	Author   *User  `json:"author,omitempty" orm:"belongs_to,table:user,fk:author_id"`
}
```

## Loading

```go
// By name. Dots load relations of relations.
users, err := orm.Query[User](db).WithNames("Posts.Author", "Likes").All(ctx)

// By type, checked by the compiler.
posts, err := orm.Query[Post](db).With[*User]().All(ctx)

// By type and name, when two fields share a type.
users, err = orm.Query[User](db).WithField[[]Post]("Posts").All(ctx)
```

Each relation costs one extra query, however many parents there are. Soft-deleted related records are left out.

## Kinds

| Tag | Use it when |
|-----|-------------|
| `has_many,table:T,fk:F` | Records in `T` point at this one through column `F` |
| `has_one,table:T,fk:F` | The same, but you want a single record |
| `belongs_to,table:T,fk:F` | This record points at one in `T` through its own column `F` |
| `graph,edge:E,table:T` | Follow `->E->T` edges; add `,in` to follow `<-E<-T` |
| `fetch` | The field itself stores record links, expanded with `FETCH` |

`fetch` relations can only be nested with other `fetch` relations.

## Foreign keys: use `link`

SurrealDB treats the text `'user:abc'` and the record link `user:abc` as different values. Add `orm:"link"` to a string foreign key to store a real link while keeping a simple `string` in Go. You can then use a typed column and filter by id:

```go
t.Record("author_id", "user")
```

```go
posts, err := orm.Query[Post](db).WhereEq("author_id", user.ID).All(ctx)
```

Without the tag the id is stored as text. Relations still load, since the ORM matches both forms, but the database cannot check the type or follow the link.

## Graph edges

Edges are SurrealDB's many-to-many. Create them with `Relate`, optionally with data on the edge:

```go
alice := models.NewRecordID("user", "alice")
hello := models.NewRecordID("post", "hello")

q := orm.Query[User](db)
edge, err := q.Relate(ctx, alice, "likes", hello, map[string]any{"stars": 5})
err = q.Unrelate(ctx, alice, "likes", hello)
```

Define the edge table in a [migration](migrations.md) with `t.Edge("user", "post")`.

## One-off lookups

To follow a relation without declaring a field:

```go
posts, err := orm.Query[User](db).WhereEq("name", "Alice").HasMany[Post](ctx, "post", "author_id")
author, err := orm.Query[Post](db).WhereEq("title", "Hello").BelongsTo[User](ctx, "user", "author_id")
```

`Associate` and `Dissociate` set and clear a foreign key on the first matching record:

```go
post, err := orm.Query[Post](db).WhereEq("title", "Hello").Associate(ctx, "author_id", user)
```
