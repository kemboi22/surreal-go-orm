# Models

A model is a plain struct. Fields with a `json` name are stored under that name; fields without one are never written.

```go
type User struct {
	ID        string     `json:"id,omitempty"`
	Name      string     `json:"name"`
	Nickname  *string    `json:"nickname"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	DeletedAt *time.Time `json:"deleted_at"`
}
```

Use a pointer for a value that may be absent. Embedded structs work, so shared fields can live in a base struct.

## Table names

The table is the snake_case type name: `User` is `user`, `BlogPost` is `blog_post`. Change it for the model, or for one query:

```go
func (User) TableName() string { return "people" }
```

```go
orm.Query[User](db, "archived_user")
```

## Ids

`ID` holds the full record id, such as `user:abc`. Methods that take an id accept any of these:

```go
q := orm.Query[User](db)
q.Find(ctx, "abc")
q.Find(ctx, "user:abc")
q.Find(ctx, 42)
q.Find(ctx, models.NewRecordID("user", "abc"))
```

Text follows SurrealQL rules: `"user:42"` is the integer key 42, and `"user:⟨42⟩"` is the string key "42". For array or object keys, declare the field as `models.RecordID`.

## Timestamps

If the model has `created_at` or `updated_at`, the ORM maintains them. `created_at` is set once, and `updated_at` changes on every update. All times are stored in UTC.

## Soft deletes

A `deleted_at` field turns on soft deletes. `Delete` then sets the field instead of removing the record, and every query and bulk update skips deleted records.

```go
q := orm.Query[User](db)
q.Delete(ctx, id)             // sets deleted_at
q.Find(ctx, id)               // nil
q.WithTrashed().Find(ctx, id) // found
q.OnlyTrashed().All(ctx)      // only deleted records
q.Restore(ctx, id)            // bring it back
q.ForceDelete(ctx, id)        // remove it for good
```

## Hooks

Implement any of these methods on the pointer type. An error from a "before" hook cancels the operation.

| Method | Runs |
|--------|------|
| `Saving() error` | before create and update |
| `Creating() error`, `Updating() error`, `Deleting() error` | before that operation |
| `Created()`, `Updated()`, `Deleted()` | after that operation |
| `Saved()` | after create and update |

```go
func (u *User) Saving() error {
	if u.Name == "" {
		return errors.New("name is required")
	}
	u.Name = strings.TrimSpace(u.Name)
	return nil
}
```

Changes a before hook makes to the model are saved. Bulk operations (`UpdateWhere`, `DeleteWhere`, `Increment`) do not run hooks. `CreateMany` does, once per record. `Upsert` runs only `Saving` and `Saved`.

## Mass assignment

`CreateFromMap`, `FirstOrCreate`, `FirstOrNew` and `UpdateOrCreate` take maps, which often come from a request. Tags control which keys they accept:

```go
type Account struct {
	ID    string `json:"id,omitempty"`
	Email string `json:"email"`
	Admin bool   `json:"admin" orm:"guarded"` // never assigned from a map
}
```

Mark fields `orm:"fillable"` instead to allow only those fields. `Update` and `UpdateWhere` write every key you give them, so filter untrusted input first.

## Tag reference

| `orm` tag | Meaning |
|-----------|---------|
| `fillable`, `guarded` | Mass assignment rules |
| `link` | Store this string field as a record link |
| `has_many`, `has_one`, `belongs_to`, `graph`, `fetch` | [Relationships](relationships.md) |
