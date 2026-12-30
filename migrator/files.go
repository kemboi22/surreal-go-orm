package migrator

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	surrealgoorm "github.com/kemboi22/surreal-go-orm"
)

const (
	upSuffix   = ".up.surql"
	downSuffix = ".down.surql"

	// noTransaction, on a line of its own, opts a file out of the transaction
	// it would otherwise run in.
	noTransaction = "-- migrate:no-transaction"
)

var nameRe = regexp.MustCompile(`^[a-z0-9_]+$`)

// FileMigration is a migration read from a pair of .surql files.
type FileMigration struct {
	name     string
	up, down string
	hasDown  bool
}

// Name is the file name without its suffix, e.g. "20260102150405_create_user".
func (f *FileMigration) Name() string { return f.name }

// Up runs the .up.surql file.
func (f *FileMigration) Up(ctx context.Context, s surrealgoorm.Schema) error {
	return s.Exec(ctx, f.up)
}

// Down runs the .down.surql file.
func (f *FileMigration) Down(ctx context.Context, s surrealgoorm.Schema) error {
	if !f.hasDown {
		return fmt.Errorf("there is no %s%s file", f.name, downSuffix)
	}
	return s.Exec(ctx, f.down)
}

// Load reads every migration in the root of fsys, oldest first. fsys can be a
// directory (os.DirFS) or files compiled into the program (embed.FS).
func Load(fsys fs.FS) ([]surrealgoorm.Migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("migrator: reading migrations: %w", err)
	}
	byName := map[string]*FileMigration{}
	hasUp := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".surql") {
			continue
		}
		name, isUp := strings.CutSuffix(e.Name(), upSuffix)
		if !isUp {
			var isDown bool
			if name, isDown = strings.CutSuffix(e.Name(), downSuffix); !isDown {
				return nil, fmt.Errorf("migrator: %s must end in %s or %s", e.Name(), upSuffix, downSuffix)
			}
		}
		body, err := fs.ReadFile(fsys, e.Name())
		if err != nil {
			return nil, fmt.Errorf("migrator: %w", err)
		}
		m := byName[name]
		if m == nil {
			m = &FileMigration{name: name}
			byName[name] = m
		}
		if isUp {
			m.up, hasUp[name] = string(body), true
		} else {
			m.down, m.hasDown = string(body), true
		}
	}
	names := make([]string, 0, len(byName))
	for name := range byName {
		if !hasUp[name] {
			return nil, fmt.Errorf("migrator: %s%s has no matching %s file", name, downSuffix, upSuffix)
		}
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]surrealgoorm.Migration, len(names))
	for i, name := range names {
		out[i] = byName[name]
	}
	return out, nil
}

// CreateFiles writes a new, timestamped pair of migration files into dir and
// returns their paths. Names like "create_user" and "add_phone_to_user" start
// from a matching template.
func CreateFiles(dir, name string) (up, down string, err error) {
	name = strings.ToLower(strings.NewReplacer(" ", "_", "-", "_").Replace(strings.TrimSpace(name)))
	if !nameRe.MatchString(name) {
		return "", "", fmt.Errorf("migrator: invalid migration name %q: use letters, digits and underscores", name)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", "", err
	}
	stamp, err := nextStamp(dir, time.Now().UTC())
	if err != nil {
		return "", "", err
	}
	base := filepath.Join(dir, stamp+"_"+name)
	up, down = base+upSuffix, base+downSuffix
	upBody, downBody := template(name)
	if err := writeNew(up, upBody); err != nil {
		return "", "", err
	}
	if err := writeNew(down, downBody); err != nil {
		return "", "", errors.Join(err, os.Remove(up))
	}
	return up, down, nil
}

const stampLayout = "20060102150405"

// nextStamp returns a timestamp later than every migration in dir, so files
// created within the same second still sort in creation order.
func nextStamp(dir string, now time.Time) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	now = now.Truncate(time.Second)
	for _, e := range entries {
		prefix, _, _ := strings.Cut(e.Name(), "_")
		if t, err := time.Parse(stampLayout, prefix); err == nil && !now.After(t) {
			now = t.Add(time.Second)
		}
	}
	return now.Format(stampLayout), nil
}

func writeNew(path, body string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = f.WriteString(body)
	return errors.Join(err, f.Close())
}

var (
	createRe = regexp.MustCompile(`^create_([a-z_][a-z0-9_]*?)(?:_table)?$`)
	addRe    = regexp.MustCompile(`^add_([a-z_][a-z0-9_]*)_to_([a-z_][a-z0-9_]*?)(?:_table)?$`)
)

func template(name string) (up, down string) {
	if m := createRe.FindStringSubmatch(name); m != nil {
		return fmt.Sprintf(`DEFINE TABLE %[1]s SCHEMAFULL;

DEFINE FIELD name ON %[1]s TYPE string;
DEFINE FIELD created_at ON %[1]s TYPE datetime DEFAULT time::now();
DEFINE FIELD updated_at ON %[1]s TYPE datetime DEFAULT time::now();
`, m[1]), fmt.Sprintf("REMOVE TABLE IF EXISTS %s;\n", m[1])
	}
	if m := addRe.FindStringSubmatch(name); m != nil {
		return fmt.Sprintf("DEFINE FIELD %s ON %s TYPE option<string>;\n", m[1], m[2]),
			fmt.Sprintf("REMOVE FIELD IF EXISTS %s ON %s;\n", m[1], m[2])
	}
	return "-- Write the change here.\n", "-- Undo the change here.\n"
}

// inTransaction reports whether a script should be wrapped in a transaction.
func inTransaction(script string) bool {
	for line := range strings.Lines(script) {
		if strings.EqualFold(strings.TrimSpace(line), noTransaction) {
			return false
		}
	}
	return true
}
