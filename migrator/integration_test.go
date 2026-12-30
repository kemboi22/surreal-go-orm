package migrator

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	surrealgoorm "github.com/kemboi22/surreal-go-orm"
	"github.com/surrealdb/surrealdb.go"
)

type tableMigration struct{ name, table string }

func (m tableMigration) Name() string { return m.name }
func (m tableMigration) Up(ctx context.Context, s surrealgoorm.Schema) error {
	return s.CreateTable(ctx, m.table, func(t *surrealgoorm.Table) { t.String("name") })
}
func (m tableMigration) Down(ctx context.Context, s surrealgoorm.Schema) error {
	return s.DropTable(ctx, m.table)
}

func testDB(t *testing.T) (context.Context, *surrealdb.DB) {
	t.Helper()
	if os.Getenv("SURREALDB_INTEGRATION") == "" {
		t.Skip("set SURREALDB_INTEGRATION=1 to run")
	}
	ctx := context.Background()
	db, err := surrealdb.FromEndpointURLString(ctx, os.Getenv("SURREALDB_URL"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(ctx) })
	if _, err := db.SignIn(ctx, surrealdb.Auth{Username: "root", Password: "root"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Use(ctx, "test", "migrator_test"); err != nil {
		t.Fatal(err)
	}
	return ctx, db
}

func TestIntegrationMigrator(t *testing.T) {
	ctx, db := testDB(t)
	a, b := tableMigration{"001", "mig_a"}, tableMigration{"002", "mig_b"}
	m := New(db, a)
	m.Table = "it_migrations"
	defer surrealgoorm.Schema{Db: db}.DropTable(ctx, m.Table)
	defer surrealgoorm.Schema{Db: db}.DropTable(ctx, m.Table+"_lock")

	step := func(what string, fn func(context.Context) ([]string, error), want int) {
		t.Helper()
		if got, err := fn(ctx); err != nil || len(got) != want {
			t.Fatalf("%s: %v %v", what, got, err)
		}
	}
	step("first up", m.Up, 1)
	step("repeat up", m.Up, 0)
	m.migrations = append(m.migrations, b)
	step("second up", m.Up, 1)
	step("rollback", m.Rollback, 1)
	st, err := m.Status(ctx)
	if err != nil || !st[0].Applied || st[0].RanAt.IsZero() || st[1].Applied {
		t.Fatalf("status: %+v %v", st, err)
	}
	step("rollback", m.Rollback, 1)
	step("nothing left", m.Rollback, 0)
}

func TestIntegrationFileMigrations(t *testing.T) {
	ctx, db := testDB(t)
	files := fstest.MapFS{
		"1_a.up.surql":   {Data: []byte("DEFINE TABLE f_a SCHEMAFULL; DEFINE FIELD n ON f_a TYPE int; -- no newline")},
		"1_a.down.surql": {Data: []byte("REMOVE TABLE f_a")},
		"2_b.up.surql":   {Data: []byte("DEFINE TABLE f_b SCHEMALESS;\nCREATE f_b:1;\nCREATE f_a:1 SET n = 'x';")},
		"3_c.up.surql":   {Data: []byte("-- migrate:no-transaction\nDEFINE TABLE f_c SCHEMALESS;")},
		"3_c.down.surql": {Data: []byte("REMOVE TABLE f_c;")},
	}
	load := func() *Migrator {
		migs, err := Load(files)
		if err != nil {
			t.Fatal(err)
		}
		m := New(db, migs...)
		m.Table = "it_file_migrations"
		return m
	}
	m := load()
	schema := surrealgoorm.Schema{Db: db}
	defer func() {
		for _, n := range []string{"f_a", "f_b", "f_c", m.Table, m.Table + "_lock"} {
			schema.DropTable(ctx, n)
		}
	}()
	exists := func(table string) bool {
		return surrealgoorm.Exec(ctx, db, "SELECT * FROM "+table, nil) == nil
	}

	ran, err := m.Up(ctx)
	if len(ran) != 1 || err == nil || !strings.Contains(err.Error(), "2_b") || !strings.Contains(err.Error(), "coerce") {
		t.Fatalf("up: %v %v", ran, err)
	}
	if strings.Contains(err.Error(), "not executed") {
		t.Errorf("noisy error: %v", err)
	}
	if !exists("f_a") || exists("f_b") {
		t.Error("a failed migration must leave nothing behind")
	}

	files["2_b.up.surql"] = &fstest.MapFile{Data: []byte("DEFINE TABLE f_b SCHEMALESS;")}
	m = load()
	if ran, err := m.Up(ctx); err != nil || len(ran) != 2 {
		t.Fatalf("retry: %v %v", ran, err)
	}
	// 2_b has no down file, so the batch stops there after undoing 3_c.
	if undone, err := m.Rollback(ctx); err == nil || len(undone) != 1 || exists("f_c") {
		t.Fatalf("rollback without down file: %v %v", undone, err)
	}
	files["2_b.down.surql"] = &fstest.MapFile{Data: []byte("REMOVE TABLE f_b;")}
	m = load()
	for _, table := range []string{"f_b", "f_a"} {
		if undone, err := m.Rollback(ctx); err != nil || len(undone) != 1 || exists(table) {
			t.Fatalf("rollback %s: %v %v", table, undone, err)
		}
	}

	release, err := m.lock(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Up(ctx); !errors.Is(err, ErrLocked) {
		t.Errorf("second run should be locked out, got %v", err)
	}
	release()
	if _, err := m.Up(ctx); err != nil {
		t.Errorf("after unlock: %v", err)
	}
}
