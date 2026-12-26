package migrator

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	surrealgoorm "github.com/kemboi22/surreal-go-orm"
	"github.com/surrealdb/surrealdb.go"
)

// DefaultTable is where applied migrations are recorded.
const DefaultTable = "migrations"

// Migrator runs migrations in order and remembers which ones have been
// applied, so each runs once and can be rolled back.
//
// A migration and its bookkeeping record are separate statements. If a
// migration fails halfway it is not recorded and will run again, so prefer the
// Schema helpers, which are safe to repeat. Run one Migrator at a time.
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

// Up applies every pending migration as one batch and returns the names that
// ran. It stops at the first failure.
func (m *Migrator) Up(ctx context.Context) ([]string, error) {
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
		if err := mig.Up(ctx, m.schema()); err != nil {
			return ran, fmt.Errorf("migrator: %s: %w", mig.Name(), err)
		}
		rec := &Record{Name: mig.Name(), Batch: batch, RanAt: time.Now()}
		if _, err := m.records().Create(ctx, rec); err != nil {
			return ran, fmt.Errorf("migrator: recording %s: %w", mig.Name(), err)
		}
		ran = append(ran, mig.Name())
	}
	return ran, nil
}

// Rollback reverts the most recent batch, newest migration first, and returns
// the names that were reverted.
func (m *Migrator) Rollback(ctx context.Context) ([]string, error) {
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
		if err := mig.Down(ctx, m.schema()); err != nil {
			return reverted, fmt.Errorf("migrator: %s: %w", mig.Name(), err)
		}
		if err := m.records().Delete(ctx, rec.ID); err != nil {
			return reverted, fmt.Errorf("migrator: unrecording %s: %w", mig.Name(), err)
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
