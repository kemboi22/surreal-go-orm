package surrealgoorm

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"
	"github.com/surrealdb/surrealdb.go/pkg/models"
)

type BlogPost struct {
	ID string `json:"id,omitempty"`
}
type customTable struct{}

func (customTable) TableName() string { return "legacy_things" }

func TestTableNameInference(t *testing.T) {
	if got := Query[BlogPost](nil).table; got != "blog_post" {
		t.Errorf("got %q", got)
	}
	if got := Query[customTable](nil).table; got != "legacy_things" {
		t.Errorf("got %q", got)
	}
	for in, want := range map[string]string{"User": "user", "HTTPServer": "http_server", "userID": "user_id", "A": "a"} {
		if got := snakeCase(in); got != want {
			t.Errorf("snakeCase(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuilderIsImmutable(t *testing.T) {
	base := Query[BlogPost](nil).WhereEq("x", 0)
	a := base.WhereEq("name", "a").OrderBy("name")
	b := base.WhereEq("name", "b").Limit(3)
	if got, want := base.ToSQL(), "SELECT * FROM blog_post WHERE x = 0"; got != want {
		t.Errorf("base changed: %s", got)
	}
	if got, want := a.ToSQL(), "SELECT * FROM blog_post WHERE x = 0 AND name = 'a' ORDER BY name"; got != want {
		t.Errorf("a: %s", got)
	}
	if got, want := b.ToSQL(), "SELECT * FROM blog_post WHERE x = 0 AND name = 'b' LIMIT 3"; got != want {
		t.Errorf("b: %s", got)
	}
}

func TestConditionSQL(t *testing.T) {
	q := Query[BlogPost](nil)
	type M = Model[BlogPost]
	cases := []struct{ got, want string }{
		{q.WhereEq("a", 1).WhereGroup(func(q *M) *M { return q.WhereEq("b", 2).OrWhere("c", ">", 3) }).WhereNot("d", 4).ToSQL(),
			"a = 1 AND (b = 2 OR c > 3) AND d != 4"},
		{q.WhereBetween("age", 1, 9).ToSQL(), "age >= 1 AND age <= 9"},
		{q.WhereNotIn("s", []any{"x"}).ToSQL(), "s NOT IN ['x']"},
		{q.WhereNull("n").ToSQL(), "(n IS NONE OR n IS NULL)"},
		{q.WhereEq("none", 1).ToSQL(), "`none` = 1"},
		{q.WhereEq("address.city", "x").ToSQL(), "address.city = 'x'"},
		{q.WhereRaw("a ?? b = ? AND c = '?'", 5).ToSQL(), "(a ?? b = 5 AND c = '?')"},
		{q.WhereEq("name", "O'Brien").ToSQL(), `name = 'O\'Brien'`},
		{q.WhereEq("id", "blog_post:1").ToSQL(), "id = blog_post:1"},
		{q.When(false, func(q *M) *M { return q.WhereEq("z", 1) }).WhereEq("y", 1).ToSQL(), "y = 1"},
	}
	for _, c := range cases {
		if want := "SELECT * FROM blog_post WHERE " + c.want; c.got != want {
			t.Errorf("got  %s\nwant %s", c.got, want)
		}
	}
	many := q
	for i := range 12 {
		many = many.WhereEq("c", i)
	}
	if !strings.HasSuffix(many.ToSQL(), "c = 9 AND c = 10 AND c = 11") {
		t.Errorf("placeholders above 9 are wrong: %s", many.ToSQL())
	}
}

func TestRejectsInjectionAndMistakes(t *testing.T) {
	q := Query[BlogPost](nil)
	for name, m := range map[string]*Model[BlogPost]{
		"order":        q.OrderBy("name; DELETE user"),
		"direction":    q.OrderBy("name", "DESC; DELETE user"),
		"column":       q.WhereEq("a = 1 OR 1", 1),
		"operator":     q.Where("a", "= 1 OR 1 =", 1),
		"placeholders": q.WhereRaw("a = ? AND b = ?", 1),
		"group":        q.WhereGroup(func(q *Model[BlogPost]) *Model[BlogPost] { return q.OrderBy("1 1").WhereEq("a", 1) }),
	} {
		if _, err := m.All(t.Context()); err == nil || err == errNoConnection {
			t.Errorf("%s: expected a builder error, got %v", name, err)
		}
	}
	for _, op := range []string{"=", "!=", ">=", "IN", "NOT IN", "CONTAINSANY", "@@", "@1@", "<|10,COSINE|>", "<|10,40|>", "IS NOT"} {
		if err := q.Where("a", op, 1).state.err; err != nil {
			t.Errorf("operator %q rejected: %v", op, err)
		}
	}
}

func TestParseRecordIDRoundTrip(t *testing.T) {
	for _, id := range []any{"abc", int64(42), "42", "a-b", "x@y.com", "we⟩ird", `back\slash`, "a:b"} {
		rid := models.NewRecordID("user", id)
		got, ok := parseRecordID(rid.String())
		if !ok || got != rid {
			t.Errorf("%v -> %q -> %#v", id, rid.String(), got)
		}
	}
	for _, s := range []string{"", "abc", "user:", "not a table:1"} {
		if _, ok := parseRecordID(s); ok {
			t.Errorf("%q should not parse", s)
		}
	}
}

func TestEncodeValue(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	type inner struct {
		At   time.Time  `json:"at"`
		Skip *time.Time `json:"skip,omitempty"`
	}
	in := map[string]any{"a": now, "b": []inner{{At: now}}, "c": []string{"x"}, "d": 1500 * time.Millisecond, "e": &now}
	out := encodeVars(in)
	tag := encodeTime(now)
	if out["a"] != any(tag) || out["e"] != any(tag) {
		t.Errorf("time not tagged: %#v", out)
	}
	if got := out["b"].([]any)[0].(map[string]any); got["at"] != any(tag) || len(got) != 1 {
		t.Errorf("nested struct: %#v", got)
	}
	if !reflect.DeepEqual(out["c"], []string{"x"}) {
		t.Errorf("untouched value changed: %#v", out["c"])
	}
	if d := out["d"].(cbor.Tag); d.Content != [2]int64{1, 500000000} {
		t.Errorf("duration: %#v", d)
	}
	if in["a"] != any(now) {
		t.Error("input was modified")
	}
}

func TestDecodeEdgeCases(t *testing.T) {
	type Base struct {
		ID string `json:"id"`
	}
	type addr struct{ City string }
	type row struct {
		*Base
		N     int8            `json:"n"`
		F     float64         `json:"f"`
		P     *int            `json:"p"`
		Any   map[string]any  `json:"any"`
		Addr  addr            `json:"addr"`
		Link  models.RecordID `json:"link"`
		Items []addr          `json:"items"`
	}
	var r row
	err := mapToStruct(map[string]any{
		"id": models.NewRecordID("t", "1x"), "n": uint64(5), "f": uint64(2), "p": uint64(7),
		"any": map[string]any{"n": uint64(1)}, "addr": map[string]any{"city": "Nairobi"},
		"link": models.NewRecordID("u", "a"), "items": []any{map[string]any{"City": "X"}}, "unknown": 1,
	}, &r)
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != "t:1x" || r.N != 5 || r.F != 2 || *r.P != 7 || r.Addr.City != "Nairobi" || r.Link.ID != "a" || r.Items[0].City != "X" {
		t.Errorf("%+v", r)
	}
	if _, ok := r.Any["n"].(float64); !ok {
		t.Errorf("map[string]any numbers should stay float64, got %T", r.Any["n"])
	}
	if err := mapToStruct(map[string]any{"n": uint64(300)}, &r); err == nil {
		t.Error("overflow should fail")
	}
}

func BenchmarkDecodeRecord(b *testing.B) {
	now := models.CustomDateTime{Time: time.Now()}
	raw := map[string]any{"id": models.NewRecordID("users", "abc"), "name": "Alice", "email": "a@b.c",
		"age": uint64(30), "active": true, "score": 9.5, "created_at": now, "updated_at": now}
	b.ReportAllocs()
	for b.Loop() {
		var u testUser
		if err := mapToStruct(raw, &u); err != nil {
			b.Fatal(err)
		}
	}
}
func BenchmarkEncodeRecord(b *testing.B) {
	u := testUser{Name: "Alice", Email: "a@b.c", Age: 30}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := structToMap(&u); err != nil {
			b.Fatal(err)
		}
	}
}
