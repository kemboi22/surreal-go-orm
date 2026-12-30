package migrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	surrealgoorm "github.com/kemboi22/surreal-go-orm"
	"github.com/surrealdb/surrealdb.go"
)

// DefaultTable is where applied migrations are recorded.
const DefaultTable = "migrations"

// Migrator runs migrations in order and remembers which ones have been
// applied, so each runs once and can be rolled back.
//
// A file migration and its bookkeeping record are committed in one
// transaction, so it either applies completely or not at all. Go migrations
// record themselves in a separate step; one that fails halfway runs again next
// time, so prefer the Schema helpers, which are safe to repeat.
//
// Up and Rollback hold a lock in the database, so two deploys cannot migrate
// at the same time.
type Migrator struct {
	// Table overrides DefaultTable.
	Table string

	db         *surrealdb.DB
	migrations []surrealgoorm.Migration
}

// New returns a Migrator for the given migrations, which run in the order
// listed.
func New(db *surrealdb.DB, migrations ...surrealgoorm.Migration) *Migrator {
	return &Migrator{Table: DefaultTable, db: db, migrations: migrations}
}

// Record is one applied migration.
type Record struct {
	ID    string    `json:"id,omitempty"`
	Name  string    `json:"name"`
	Batch int       `json:"batch"`
	RanAt time.Time `json:"ran_at"`
}

// Status describes a registered migration.
type Status struct {
	Name    string
	Applied bool
	Batch   int
	RanAt   time.Time
}

func (m *Migrator) records() *surrealgoorm.Model[Record] {
	return surrealgoorm.Query[Record](m.db, m.Table)
}

func (m *Migrator) schema() surrealgoorm.Schema { return surrealgoorm.Schema{Db: m.db} }

func (m *Migrator) applied(ctx context.Context) (map[string]Record, error) {
	if m.db == nil {
		return nil, errors.New("migrator: no database connection")
	}
	seen := make(map[string]bool, len(m.migrations))
	for _, mig := range m.migrations {
		if seen[mig.Name()] {
			return nil, fmt.Errorf("migrator: duplicate migration name %q", mig.Name())
		}
		seen[mig.Name()] = true
	}
	err := m.schema().CreateTable(ctx, m.Table, func(t *surrealgoorm.Table) {
		t.String("name").Unique()
		t.Int("batch")
		t.Datetime("ran_at")
	})
	if err != nil {
		return nil, err
	}
	rows, err := m.records().All(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]Record, len(rows))
	for _, r := range rows {
		out[r.Name] = r
	}
	return out, nil
}

func lastBatch(applied map[string]Record) int {
	last := 0
	for _, r := range applied {
		last = max(last, r.Batch)
	}
	return last
}

// ErrLocked is returned when another migration run holds the lock.
var ErrLocked = errors.New("migrator: migrations are locked by another run; if it crashed, unlock and try again")

func (m *Migrator) lockSQL(verb string) string { return verb + " " + m.Table + "_lock:held" }

func (m *Migrator) lock(ctx context.Context) (release func(), err error) {
	if m.db == nil {
		return nil, errors.New("migrator: no database connection")
	}
	if err := surrealgoorm.Exec(ctx, m.db, m.lockSQL("CREATE")+" SET since = time::now()", nil); err != nil {
		if strings.Contains(err.Error(), "already exists") {
			return nil, ErrLocked
		}
		return nil, fmt.Errorf("migrator: locking: %w", err)
	}
	return func() {
		// Release even when ctx was cancelled mid-migration.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = m.Unlock(cctx)
	}, nil
}

// Unlock removes a lock left behind by a run that crashed. Make sure no
// migration is still running first.
func (m *Migrator) Unlock(ctx context.Context) error {
	return surrealgoorm.Exec(ctx, m.db, m.lockSQL("DELETE"), nil)
}

// apply runs a migration and records it.
func (m *Migrator) apply(ctx context.Context, mig surrealgoorm.Migration, batch int) error {
	rec := &Record{Name: mig.Name(), Batch: batch, RanAt: time.Now()}
	if f, ok := mig.(*FileMigration); ok && inTransaction(f.up) {
		return m.transact(ctx, f.up,
			"CREATE "+m.Table+" SET name = $_mig_name, batch = $_mig_batch, ran_at = $_mig_ran_at",
			map[string]any{"_mig_name": rec.Name, "_mig_batch": rec.Batch, "_mig_ran_at": rec.RanAt})
	}
	if err := mig.Up(ctx, m.schema()); err != nil {
		return err
	}
	_, err := m.records().Create(ctx, rec)
	return err
}

// revert undoes a migration and removes its record.
func (m *Migrator) revert(ctx context.Context, mig surrealgoorm.Migration, rec Record) error {
	if f, ok := mig.(*FileMigration); ok && f.hasDown && inTransaction(f.down) {
		return m.transact(ctx, f.down, "DELETE "+m.Table+" WHERE name = $_mig_name",
			map[string]any{"_mig_name": rec.Name})
	}
	if err := mig.Down(ctx, m.schema()); err != nil {
		return err
	}
	return m.records().Delete(ctx, rec.ID)
}

// transact runs script and the bookkeeping statement atomically. The line
// break and semicolon after script close a trailing comment or an unfinished
// last statement.
func (m *Migrator) transact(ctx context.Context, script, bookkeeping string, vars map[string]any) error {
	err := surrealgoorm.Exec(ctx, m.db, "BEGIN;\n"+script+"\n;\n"+bookkeeping+";\nCOMMIT;", vars)
	return rootCause(err)
}

// rootCause drops the errors SurrealDB reports for the statements around the
// one that actually failed.
func rootCause(err error) error {
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return err
	}
	var real []error
	for _, e := range flatten(joined.Unwrap()) {
		msg := e.Error()
		if !strings.Contains(msg, "was not executed due to a") && !strings.HasPrefix(msg, "Cannot COMMIT") {
			real = append(real, e)
		}
	}
	if len(real) == 0 {
		return err
	}
	return errors.Join(real...)
}

func flatten(errs []error) []error {
	var out []error
	for _, e := range errs {
		if j, ok := e.(interface{ Unwrap() []error }); ok {
			out = append(out, flatten(j.Unwrap())...)
			continue
		}
		out = append(out, e)
	}
	return out
}

// Up applies every pending migration as one batch and returns the names that
// ran. It stops at the first failure.
func (m *Migrator) Up(ctx context.Context) ([]string, error) {
	release, err := m.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	applied, err := m.applied(ctx)
	if err != nil {
		return nil, err
	}
	batch := lastBatch(applied) + 1
	var ran []string
	for _, mig := range m.migrations {
		if _, ok := applied[mig.Name()]; ok {
			continue
		}
		if err := m.apply(ctx, mig, batch); err != nil {
			return ran, fmt.Errorf("migrator: %s: %w", mig.Name(), err)
		}
		ran = append(ran, mig.Name())
	}
	return ran, nil
}

// Rollback reverts the most recent batch, newest migration first, and returns
// the names that were reverted.
func (m *Migrator) Rollback(ctx context.Context) ([]string, error) {
	release, err := m.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	applied, err := m.applied(ctx)
	if err != nil {
		return nil, err
	}
	batch := lastBatch(applied)
	known := map[string]bool{}
	for _, mig := range m.migrations {
		known[mig.Name()] = true
	}
	for name, r := range applied {
		if r.Batch == batch && !known[name] {
			return nil, fmt.Errorf("migrator: cannot roll back %q: it is not registered", name)
		}
	}
	var reverted []string
	for _, mig := range slices.Backward(m.migrations) {
		rec, ok := applied[mig.Name()]
		if !ok || rec.Batch != batch {
			continue
		}
		if err := m.revert(ctx, mig, rec); err != nil {
			return reverted, fmt.Errorf("migrator: %s: %w", mig.Name(), err)
		}
		reverted = append(reverted, mig.Name())
	}
	return reverted, nil
}

// Status lists every registered migration in order.
func (m *Migrator) Status(ctx context.Context) ([]Status, error) {
	applied, err := m.applied(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Status, len(m.migrations))
	for i, mig := range m.migrations {
		r, ok := applied[mig.Name()]
		out[i] = Status{Name: mig.Name(), Applied: ok, Batch: r.Batch, RanAt: r.RanAt}
	}
	return out, nil
}
