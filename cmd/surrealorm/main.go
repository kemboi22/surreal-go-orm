// Command surrealorm creates and runs SurrealQL migrations.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"

	surrealgoorm "github.com/kemboi22/surreal-go-orm"
	"github.com/kemboi22/surreal-go-orm/migrator"
	"github.com/surrealdb/surrealdb.go"
)

const usage = `Usage: surrealorm [flags] <command>

Commands:
  create <name>  write a new pair of .up.surql and .down.surql files
  up             run every pending migration
  down           roll back the latest batch
  status         list migrations and whether they have run
  init           create the namespace and database if they do not exist
  unlock         clear the lock left by a run that crashed

Flags:
`

const environment = `
Environment:
  SURREALDB_URL         server address (default ws://localhost:8000)
  SURREALDB_NS          namespace
  SURREALDB_DB          database
  SURREALDB_USER        user name
  SURREALDB_PASS        password
  SURREALDB_AUTH_LEVEL  root (default), namespace or database
`

type config struct{ dir, url, ns, db, user, level string }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		if !errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
		stop()
		os.Exit(1)
	}
}

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func run(ctx context.Context, args []string, out io.Writer) error {
	var c config
	fl := flag.NewFlagSet("surrealorm", flag.ContinueOnError)
	fl.StringVar(&c.dir, "dir", env("MIGRATIONS_DIR", "migrations"), "migrations directory")
	fl.StringVar(&c.url, "url", env("SURREALDB_URL", "ws://localhost:8000"), "server address")
	fl.StringVar(&c.ns, "ns", os.Getenv("SURREALDB_NS"), "namespace")
	fl.StringVar(&c.db, "db", os.Getenv("SURREALDB_DB"), "database")
	fl.StringVar(&c.user, "user", os.Getenv("SURREALDB_USER"), "user name")
	fl.StringVar(&c.level, "auth-level", env("SURREALDB_AUTH_LEVEL", "root"), "root, namespace or database")
	fl.Usage = func() {
		fmt.Fprint(fl.Output(), usage)
		fl.PrintDefaults()
		fmt.Fprint(fl.Output(), environment)
	}
	if err := fl.Parse(args); err != nil {
		return err
	}
	command := fl.Arg(0)
	want := 1
	switch command {
	case "create":
		want = 2
	case "up", "down", "status", "init", "unlock":
	case "":
		fl.Usage()
		return flag.ErrHelp
	default:
		return fmt.Errorf("unknown command %q (run with -h for help)", command)
	}
	if fl.NArg() != want {
		if command == "create" {
			return errors.New("usage: surrealorm create <name>, e.g. create_user")
		}
		return fmt.Errorf("%s takes no arguments; put flags before the command", command)
	}

	if command == "create" {
		up, down, err := migrator.CreateFiles(c.dir, fl.Arg(1))
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "created %s\ncreated %s\n", up, down)
		return nil
	}

	// Read the files first, so a mistake there is reported without a server.
	var migrations []surrealgoorm.Migration
	if command != "init" && command != "unlock" {
		if info, err := os.Stat(c.dir); err != nil || !info.IsDir() {
			return fmt.Errorf("no migrations directory %q; run \"create <name>\" to start one, or set -dir", c.dir)
		}
		var err error
		if migrations, err = migrator.Load(os.DirFS(c.dir)); err != nil {
			return err
		}
	}
	db, err := connect(ctx, c, command == "init")
	if err != nil {
		return err
	}
	defer db.Close(context.WithoutCancel(ctx))
	m := migrator.New(db, migrations...)

	switch command {
	case "init":
		fmt.Fprintf(out, "ready: namespace %s, database %s\n", c.ns, c.db)
		return nil
	case "unlock":
		if err := m.Unlock(ctx); err != nil {
			return err
		}
		fmt.Fprintln(out, "unlocked")
		return nil
	case "up":
		names, err := m.Up(ctx)
		return report(out, "applied", "nothing to migrate", names, err)
	case "down":
		names, err := m.Rollback(ctx)
		return report(out, "rolled back", "nothing to roll back", names, err)
	}
	return printStatus(ctx, out, m)
}

func report(out io.Writer, verb, none string, names []string, err error) error {
	for _, name := range names {
		fmt.Fprintln(out, verb, name)
	}
	if err == nil && len(names) == 0 {
		fmt.Fprintln(out, none)
	}
	return err
}

func printStatus(ctx context.Context, out io.Writer, m *migrator.Migrator) error {
	list, err := m.Status(ctx)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		fmt.Fprintln(out, "no migrations")
		return nil
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "MIGRATION\tSTATUS\tBATCH\tRAN AT")
	for _, s := range list {
		if s.Applied {
			fmt.Fprintf(w, "%s\tapplied\t%d\t%s\n", s.Name, s.Batch, s.RanAt.Local().Format("2006-01-02 15:04:05"))
		} else {
			fmt.Fprintf(w, "%s\tpending\t\t\n", s.Name)
		}
	}
	return w.Flush()
}

func connect(ctx context.Context, c config, create bool) (*surrealdb.DB, error) {
	if c.ns == "" || c.db == "" {
		return nil, errors.New("set SURREALDB_NS and SURREALDB_DB, or pass -ns and -db")
	}
	auth := surrealdb.Auth{Username: c.user, Password: os.Getenv("SURREALDB_PASS")}
	switch c.level {
	case "root":
	case "namespace":
		auth.Namespace = c.ns
	case "database":
		auth.Namespace, auth.Database = c.ns, c.db
	default:
		return nil, fmt.Errorf("invalid auth level %q", c.level)
	}
	db, err := surrealdb.FromEndpointURLString(ctx, c.url)
	if err != nil {
		return nil, fmt.Errorf("connecting to %s: %w", c.url, err)
	}
	err = func() error {
		if c.user != "" {
			if _, err := db.SignIn(ctx, auth); err != nil {
				return fmt.Errorf("signing in as %s: %w", c.user, err)
			}
		}
		if create {
			sql := "DEFINE NAMESPACE IF NOT EXISTS " + ident(c.ns) + "; USE NS " + ident(c.ns) +
				"; DEFINE DATABASE IF NOT EXISTS " + ident(c.db) + ";"
			if err := surrealgoorm.Exec(ctx, db, sql, nil); err != nil {
				return err
			}
		}
		return db.Use(ctx, c.ns, c.db)
	}()
	if err != nil {
		return nil, errors.Join(err, db.Close(ctx))
	}
	return db, nil
}

func ident(s string) string {
	return "`" + strings.NewReplacer(`\`, `\\`, "`", "\\`").Replace(s) + "`"
}
