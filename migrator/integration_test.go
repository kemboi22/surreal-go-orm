package migrator

import (
	"context"
	"os"
	"testing"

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

func TestIntegrationMigrator(t *testing.T) {
	if os.Getenv("SURREALDB_INTEGRATION") == "" {
		t.Skip("set SURREALDB_INTEGRATION=1 to run")
	}
	ctx := context.Background()
	db, err := surrealdb.FromEndpointURLString(ctx, os.Getenv("SURREALDB_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	if _, err := db.SignIn(ctx, surrealdb.Auth{Username: "root", Password: "root"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Use(ctx, "test", "migrator_test"); err != nil {
		t.Fatal(err)
	}
	a, b := tableMigration{"001", "mig_a"}, tableMigration{"002", "mig_b"}
	m := New(db, a)
	m.Table = "it_migrations"
	defer surrealgoorm.Schema{Db: db}.DropTable(ctx, m.Table)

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
