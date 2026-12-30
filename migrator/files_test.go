package migrator

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestCreateFilesAndLoad(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "migrations")
	// Created within one second, in non-alphabetical order.
	for _, name := range []string{"create_user", "Add Phone-to user", "backfill"} {
		if _, _, err := CreateFiles(dir, name); err != nil {
			t.Fatal(err)
		}
	}
	migs, err := Load(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range migs {
		_, name, _ := strings.Cut(m.Name(), "_")
		names = append(names, name)
	}
	if got := strings.Join(names, " "); got != "create_user add_phone_to_user backfill" {
		t.Fatalf("order: %s", got)
	}
	if up := migs[0].(*FileMigration).up; !strings.Contains(up, "DEFINE TABLE user SCHEMAFULL") {
		t.Errorf("create template: %s", up)
	}
	if down := migs[1].(*FileMigration).down; down != "REMOVE FIELD IF EXISTS phone ON user;\n" {
		t.Errorf("add template: %s", down)
	}
	for _, bad := range []string{"", "../evil", "a;b"} {
		if _, _, err := CreateFiles(dir, bad); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
}

func TestLoadRejectsBadFiles(t *testing.T) {
	for _, files := range [][]string{{"1_a.surql"}, {"1_a.down.surql"}} {
		fsys := fstest.MapFS{"README.md": {}}
		for _, f := range files {
			fsys[f] = &fstest.MapFile{}
		}
		if _, err := Load(fsys); err == nil {
			t.Errorf("%v accepted", files)
		}
	}
}

func TestNoTransactionMarker(t *testing.T) {
	if inTransaction("  -- migrate:no-transaction\nDEFINE TABLE a;") || !inTransaction("DEFINE TABLE a;") {
		t.Error("marker not honoured")
	}
}
