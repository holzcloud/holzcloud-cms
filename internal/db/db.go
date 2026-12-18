// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package db

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/pressly/goose/v3"
	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// secure_delete is ON and not FAST. FAST zeroes a freed page only when that is
// free, and leaves freed overflow pages as they were, which is exactly where a
// long text sits; an erasure should not leave the text readable in the file.
// The extra write is negligible at this size. It is in the DSN so that every
// connection of both pools has it.
const dsnTemplate = "file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-2000)&_pragma=secure_delete(1)"

// writeDSNSuffix makes transactions on the write pool take their write lock up
// front (BEGIN IMMEDIATE).
//
// With the default deferred begin, a transaction that reads first and writes
// later has to upgrade its lock mid-flight; if another connection wrote in the
// meantime SQLite returns SQLITE_BUSY immediately instead of waiting out
// busy_timeout, because backing off could deadlock. Taking the lock at BEGIN
// turns that into an ordinary wait.
const writeDSNSuffix = "&_txlock=immediate"

type DB struct {
	Write *sql.DB
	Read  *sql.DB
}

func Open(dbPath string) (*DB, error) {
	dsn := fmt.Sprintf(dsnTemplate, dbPath)

	writeDB, err := sql.Open("sqlite", dsn+writeDSNSuffix)
	if err != nil {
		return nil, fmt.Errorf("open write db: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)

	readDB, err := sql.Open("sqlite", dsn)
	if err != nil {
		writeDB.Close()
		return nil, fmt.Errorf("open read db: %w", err)
	}
	readDB.SetMaxOpenConns(5)

	var mode string
	if err := writeDB.QueryRow("PRAGMA journal_mode").Scan(&mode); err != nil {
		writeDB.Close()
		readDB.Close()
		return nil, fmt.Errorf("verify WAL: %w", err)
	}
	if mode != "wal" {
		writeDB.Close()
		readDB.Close()
		return nil, fmt.Errorf("expected WAL journal mode, got %q", mode)
	}

	slog.Info("sqlite opened", "journal_mode", mode, "path", dbPath)
	return &DB{Write: writeDB, Read: readDB}, nil
}

// migrationProvider builds the goose provider over the embedded migrations.
func migrationProvider(db *sql.DB) (*goose.Provider, error) {
	migrations, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		return nil, fmt.Errorf("migrations sub fs: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectSQLite3, db, migrations)
	if err != nil {
		return nil, fmt.Errorf("goose provider: %w", err)
	}
	return provider, nil
}

func RunMigrations(db *sql.DB) error {
	// Defence in depth: every caller that reaches the migrations asks the
	// guard first, so none of them runs against a schema a newer binary wrote.
	if err := RefuseNewerSchema(context.Background(), db); err != nil {
		return err
	}
	provider, err := migrationProvider(db)
	if err != nil {
		return err
	}
	return applyMigrations(provider)
}

// applyMigrations applies what provider has pending and logs one "migration
// applied" line per file it applied, also when a later file fails.
//
// Each SQL migration runs in a transaction of its own, so when a later file
// fails, goose returns a *goose.PartialError and the earlier files of the same
// run stay committed. Without their lines the journal of a failed update named
// only the failure, and the operator could not read the level
// the database was left at from it. It takes the provider so a test can hand
// it migrations of its own.
func applyMigrations(provider *goose.Provider) error {
	results, err := provider.Up(context.Background())
	if err != nil {
		var partial *goose.PartialError
		if errors.As(err, &partial) {
			logApplied(partial.Applied)
		}
		return fmt.Errorf("goose up: %w", err)
	}
	logApplied(results)
	return nil
}

func logApplied(results []*goose.MigrationResult) {
	for _, r := range results {
		slog.Info("migration applied",
			"version", r.Source.Version,
			"type", r.Source.Type,
			"duration_ms", r.Duration.Milliseconds(),
		)
	}
}

func (d *DB) Close() {
	d.Write.Close()
	d.Read.Close()
}
