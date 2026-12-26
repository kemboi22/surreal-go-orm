package surrealgoorm

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/surrealdb/surrealdb.go"
	"github.com/surrealdb/surrealdb.go/pkg/models"
)

type itAuthor struct {
	ID        string        `json:"id,omitempty"`
	Name      string        `json:"name"`
	Age       int           `json:"age"`
	Nick      *string       `json:"nick"`
	Took      time.Duration `json:"took"`
	CreatedAt time.Time     `json:"created_at"`
	UpdatedAt time.Time     `json:"updated_at"`
	DeletedAt *time.Time    `json:"deleted_at"`
	Books     []itBook      `json:"books,omitempty" orm:"has_many,table:it_book,fk:author_id"`
	Likes     []itBook      `json:"likes,omitempty" orm:"graph,edge:it_likes,table:it_book"`
}

type itBook struct {
	ID        string     `json:"id,omitempty"`
	Title     string     `json:"title"`
	AuthorID  string     `json:"author_id" orm:"link"`
	DeletedAt *time.Time `json:"deleted_at"`
	Author    *itAuthor  `json:"author,omitempty" orm:"belongs_to,table:it_author,fk:author_id"`
	Fans      []itAuthor `json:"fans,omitempty" orm:"graph,edge:it_likes,table:it_author,in"`
}

func must[V any](v V, err error) func(*testing.T) V {
	return func(t *testing.T) V {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func setupLibrary(t *testing.T) (context.Context, *surrealdb.DB) {
	skipIfNoDB(t)
	db, ctx := getTestDB(t), context.Background()
	schema := Schema{Db: db}
	drop := func() {
		for _, n := range []string{"it_likes", "it_book", "it_author"} {
			if err := schema.DropTable(ctx, n); err != nil {
				t.Error(err)
			}
		}
	}
	drop()
	t.Cleanup(func() { drop(); db.Close(ctx) })
	for name, fn := range map[string]func(*Table){
		"it_author": func(t *Table) {
			t.String("name").Index()
			t.Int("age").Default(18).Assert("$value >= 0")
			t.String("nick").Nullable()
			t.Duration("took")
			t.Timestamps()
			t.SoftDeletes()
		},
		"it_book": func(t *Table) {
			t.String("title")
			t.Record("author_id", "it_author").Nullable()
			t.SoftDeletes()
			t.UniqueIndex("author_id", "title")
		},
		"it_likes": func(t *Table) { t.Edge("it_author", "it_book") },
	} {
		for range 2 { // must be repeatable
			if err := schema.CreateTable(ctx, name, fn); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
	}
	return ctx, db
}

func TestIntegrationWrites(t *testing.T) {
	ctx, db := setupLibrary(t)
	q := Query[itAuthor](db, "it_author")
	nick := "al"
	a := must(q.Create(ctx, &itAuthor{Name: "Alice", Age: 30, Nick: &nick, Took: 90 * time.Second}))(t)
	if a.ID == "" || a.CreatedAt.IsZero() || a.Took != 90*time.Second {
		t.Fatalf("create: %+v", a)
	}
	created, updated := a.CreatedAt, a.UpdatedAt

	a.Nick, a.Age = nil, 31
	must(q.Save(ctx, a))(t)
	got := must(q.FindOrFail(ctx, a.ID))(t)
	if got.Nick != nil || got.Age != 31 || !got.CreatedAt.Equal(created) || !got.UpdatedAt.After(updated) {
		t.Fatalf("save: %+v", got)
	}

	if _, err := q.Update(ctx, "missing", map[string]any{"age": 1}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update missing: %v", err)
	}
	if err := q.Delete(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing: %v", err)
	}
	if _, err := q.Increment(ctx, "missing", "age", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("increment missing: %v", err)
	}
	if _, err := q.Update(ctx, a.ID, map[string]any{"age = 1, name": "x"}); err == nil {
		t.Error("injected column accepted")
	}

	u := must(q.Upsert(ctx, "bob", &itAuthor{Name: "Bob"}))(t)
	first := u.CreatedAt
	u = must(q.Upsert(ctx, "bob", &itAuthor{Name: "Bobby"}))(t)
	if u.ID != "it_author:bob" || u.Name != "Bobby" || !u.CreatedAt.Equal(first) {
		t.Errorf("upsert: %+v", u)
	}

	// Bulk writes must not touch trashed rows.
	if err := q.Delete(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	if rows := must(q.UpdateWhere(ctx, map[string]any{"age": 50}))(t); len(rows) != 1 {
		t.Errorf("UpdateWhere touched %d rows", len(rows))
	}
	if n := must(q.OnlyTrashed().Count(ctx))(t); n != 1 {
		t.Errorf("trashed = %d", n)
	}
	if n := len(must(q.WhereEq("name", "x").OrWhereEq("name", "Bobby").All(ctx))(t)); n != 0 {
		t.Errorf("OR leaked %d trashed rows", n)
	}
	if err := q.Restore(ctx, "bob"); err != nil {
		t.Fatal(err)
	}
	if n := must(q.Count(ctx))(t); n != 2 {
		t.Errorf("after restore = %d", n)
	}
}

func TestIntegrationReads(t *testing.T) {
	ctx, db := setupLibrary(t)
	q := Query[itAuthor](db, "it_author")
	var in []itAuthor
	for i := range 25 {
		in = append(in, itAuthor{Name: fmt.Sprintf("n%02d", i), Age: i})
	}
	must(q.CreateMany(ctx, in))(t)

	if avg := must(q.Avg(ctx, "age"))(t); avg != 12 {
		t.Errorf("avg = %v", avg)
	}
	if v := must(q.WhereEq("age", 999).Avg(ctx, "age"))(t); v != 0 {
		t.Errorf("empty avg = %v", v)
	}
	for _, fn := range []func(context.Context, string) (float64, error){q.WhereEq("age", 999).Min, q.WhereEq("age", 999).Max, q.WhereEq("age", 999).Sum} {
		if v := must(fn(ctx, "age"))(t); v != 0 {
			t.Errorf("empty aggregate = %v", v)
		}
	}
	p := must(q.OrderBy("age").Where("age", ">=", 5).Paginate(ctx, 2, 8))(t)
	if p.Total != 20 || p.LastPage != 3 || p.From != 9 || p.To != 16 || p.Data[0].Age != 13 {
		t.Errorf("page: %+v", p)
	}
	names := must(q.OrderByDesc("age").Limit(2).Pluck[string](ctx, "name"))(t)
	if len(names) != 2 || names[0] != "n24" {
		t.Errorf("pluck: %v", names)
	}
	if !must(q.Exists(ctx))(t) || must(q.WhereEq("age", 999).Exists(ctx))(t) {
		t.Error("exists")
	}
	if n := len(must(q.WhereNull("nick").All(ctx))(t)); n != 25 {
		t.Errorf("WhereNull found %d", n)
	}
	seen := map[string]bool{}
	for a, err := range q.Where("age", "<", 3).OrWhere("age", ">=", 5).Each(ctx, 4) {
		if err != nil {
			t.Fatal(err)
		}
		seen[a.ID] = true
	}
	if len(seen) != 23 {
		t.Errorf("each visited %d", len(seen))
	}
	if got := must(q.FindMany(ctx, in[0].ID, in[1].ID, "nope"))(t); len(got) != 2 {
		t.Errorf("FindMany: %d", len(got))
	}
	if got := must(q.WhereEq("id", in[3].ID).First(ctx))(t); got == nil || got.Age != 3 {
		t.Errorf("WhereEq id: %+v", got)
	}
	if _, err := q.WhereEq("age", 999).FirstOrFail(ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("FirstOrFail: %v", err)
	}
}

func TestIntegrationRelationKinds(t *testing.T) {
	ctx, db := setupLibrary(t)
	authors, books := Query[itAuthor](db, "it_author"), Query[itBook](db, "it_book")
	a := must(authors.Create(ctx, &itAuthor{Name: "Alice"}))(t)
	b := must(authors.Create(ctx, &itAuthor{Name: "Bob"}))(t)
	b1 := must(books.Create(ctx, &itBook{Title: "One", AuthorID: a.ID}))(t)
	b2 := must(books.Create(ctx, &itBook{Title: "Two", AuthorID: a.ID}))(t)
	must(books.Create(ctx, &itBook{Title: "Orphan"}))(t)
	rid := func(s string) models.RecordID { r, _ := parseRecordID(s); return r }
	for _, bk := range []string{b1.ID, b2.ID} {
		must(authors.Relate(ctx, rid(b.ID), "it_likes", rid(bk), nil))(t)
	}

	if n := must(books.WhereEq("author_id", a.ID).Count(ctx))(t); n != 2 {
		t.Errorf("link filter found %d", n)
	}
	got := must(authors.WithNames("Books.Fans", "Likes.Author").OrderBy("name").All(ctx))(t)
	if len(got) != 2 || len(got[0].Books) != 2 || len(got[0].Books[0].Fans) != 1 || got[0].Books[0].Fans[0].Name != "Bob" {
		t.Fatalf("has_many + nested graph: %+v", got)
	}
	if len(got[1].Likes) != 2 || got[1].Likes[0].Author == nil || got[1].Likes[0].Author.Name != "Alice" {
		t.Fatalf("graph + nested belongs_to: %+v", got[1])
	}

	if err := books.Delete(ctx, b1.ID); err != nil {
		t.Fatal(err)
	}
	if err := authors.Unrelate(ctx, rid(b.ID), "it_likes", rid(b2.ID)); err != nil {
		t.Fatal(err)
	}
	got = must(authors.WithNames("Books", "Likes").OrderBy("name").All(ctx))(t)
	if len(got[0].Books) != 1 || len(got[1].Likes) != 0 {
		t.Errorf("trashed or unrelated records loaded: %+v", got)
	}
	if authors.WithNames("Books.Typo").state.err == nil {
		t.Error("bad nested path accepted")
	}
}

func TestIntegrationTransact(t *testing.T) {
	ctx, db := setupLibrary(t)
	boom := errors.New("boom")
	err := Transact(ctx, db, func(tx *Transaction) error {
		must(tx.Query[itAuthor]("it_author").Create(ctx, &itAuthor{Name: "Ghost"}))(t)
		return boom
	})
	if !errors.Is(err, boom) {
		t.Errorf("got %v", err)
	}
	func() {
		defer func() { _ = recover() }()
		_ = Transact(ctx, db, func(tx *Transaction) error {
			must(tx.Query[itAuthor]("it_author").Create(ctx, &itAuthor{Name: "Ghost"}))(t)
			panic("x")
		})
	}()
	err = Transact(ctx, db, func(tx *Transaction) error {
		_, err := tx.Query[itAuthor]("it_author").Create(ctx, &itAuthor{Name: "Real"})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if names := must(Query[itAuthor](db, "it_author").Pluck[string](ctx, "name"))(t); len(names) != 1 || names[0] != "Real" {
		t.Errorf("names = %v", names)
	}
}

type itHooked struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

func (h *itHooked) Saving() error {
	if h.Name == "" {
		return errors.New("name required")
	}
	h.Slug = "slug-" + h.Name
	return nil
}

func TestIntegrationHooks(t *testing.T) {
	skipIfNoDB(t)
	db, ctx := getTestDB(t), context.Background()
	defer db.Close(ctx)
	defer Schema{Db: db}.DropTable(ctx, "it_hooked")
	q := Query[itHooked](db, "it_hooked")
	h := must(q.Create(ctx, &itHooked{Name: "a"}))(t)
	if got := must(q.Update(ctx, h.ID, map[string]any{"name": "b"}))(t); got.Slug != "slug-b" {
		t.Errorf("hook change not saved by Update: %+v", got)
	}
	h.Name = "c"
	must(q.Save(ctx, h))(t)
	if got := must(q.Find(ctx, h.ID))(t); got.Slug != "slug-c" {
		t.Errorf("hook change not saved by Save: %+v", got)
	}
	if _, err := q.Update(ctx, h.ID, map[string]any{"name": ""}); err == nil {
		t.Error("hook should abort update")
	}
}
