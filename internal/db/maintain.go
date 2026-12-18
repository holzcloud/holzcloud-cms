// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/pressly/goose/v3"
)

// QuickCheck runs PRAGMA quick_check and returns its verdict, "ok" when the
// database is sound.
//
// quick_check is used rather than integrity_check because it catches exactly
// the page-level damage a power cut produces, at a fraction of the cost —
// which matters when it runs at every start.
func QuickCheck(ctx context.Context, db *sql.DB) (string, error) {
	var result string
	if err := db.QueryRowContext(ctx, `PRAGMA quick_check(1)`).Scan(&result); err != nil {
		return "", fmt.Errorf("quick_check: %w", err)
	}
	return result, nil
}

// CurrentVersion reports the applied schema version.
func CurrentVersion(db *sql.DB) (int64, error) {
	version, err := goose.GetDBVersion(db)
	if err != nil {
		return 0, fmt.Errorf("schema version: %w", err)
	}
	return version, nil
}

// HasPendingMigrations reports whether migrations are waiting to be applied.
// It is asked before RunMigrations so a snapshot can be taken first.
func HasPendingMigrations(db *sql.DB) (bool, error) {
	provider, err := migrationProvider(db)
	if err != nil {
		return false, err
	}
	status, err := provider.Status(context.Background())
	if err != nil {
		return false, fmt.Errorf("migration status: %w", err)
	}
	for _, s := range status {
		if s.State == goose.StatePending {
			return true, nil
		}
	}
	return false, nil
}

// Backup writes a consistent, defragmented snapshot and verifies it.
//
// VACUUM INTO produces the snapshot through the existing pure-Go driver, so the
// backup no longer shells out to the sqlite3 CLI — the very dependency
// modernc.org/sqlite exists to avoid. The copy is then reopened and checked, because
// a backup nobody has verified is not a backup: without this a corrupted
// database was faithfully copied over the last good one until every retained
// snapshot was broken.
//
// target may be a directory, in which case a timestamped filename is used.
func Backup(ctx context.Context, database *DB, target string) (string, error) {
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		name := fmt.Sprintf("holzcloud-%s.sqlite", time.Now().UTC().Format("20060102-150405"))
		target = filepath.Join(target, name)
	}
	if _, err := os.Stat(target); err == nil {
		return "", fmt.Errorf("refusing to overwrite existing file %s", target)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return "", fmt.Errorf("create backup directory: %w", err)
	}

	// VACUUM INTO cannot take a bound parameter.
	if _, err := database.Write.ExecContext(ctx, `VACUUM INTO '`+escapeSQLiteString(target)+`'`); err != nil {
		return "", fmt.Errorf("vacuum into %s: %w", target, err)
	}

	verify, err := Open(target)
	if err != nil {
		return "", fmt.Errorf("reopen snapshot for verification: %w", err)
	}
	defer verify.Close()

	result, err := QuickCheck(ctx, verify.Read)
	if err != nil {
		return "", fmt.Errorf("verify snapshot: %w", err)
	}
	if result != "ok" {
		return "", fmt.Errorf("snapshot %s failed its integrity check: %s", target, result)
	}

	// Count the tables rather than rows of a specific one. The pre-migration
	// snapshot runs before any schema exists, so requiring a table here made
	// every first start fail.
	var tables int
	if err := verify.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'`).Scan(&tables); err != nil {
		return "", fmt.Errorf("verify snapshot contents: %w", err)
	}
	slog.Info("backup verified", "path", target, "tables", tables)
	return target, nil
}

// Compact rebuilds the database file, returning its size before and after.
//
// auto_vacuum cannot be enabled on an existing database, so reclaiming space is
// an explicit operation rather than something that happens on its own.
//
// It rebuilds the search index first and then copies the database into a new
// file that replaces the old one, so it runs with the service stopped, as the
// service user: a database renamed into place by root is a database the
// service can no longer write.
func Compact(ctx context.Context, database *DB) (before, after int64, err error) {
	path, err := databasePath(ctx, database.Read)
	if err != nil {
		return 0, 0, err
	}
	if info, statErr := os.Stat(path); statErr == nil {
		before = info.Size()
	}

	// Everything below runs on one connection, so the lock taken here is the
	// one the later steps run under.
	conn, err := database.Write.Conn(ctx)
	if err != nil {
		return before, 0, fmt.Errorf("take the write connection: %w", err)
	}
	defer conn.Close()

	// Refuse before touching anything when another process has the database
	// open. The idle connections of this handle's own read pool would count as
	// such a holder, so they are closed first.
	database.Read.SetMaxIdleConns(0)
	defer database.Read.SetMaxIdleConns(2)
	if err := lockExclusively(ctx, conn); err != nil {
		return before, 0, err
	}
	defer func() {
		// Best effort: hand the lock back if Compact fails and the caller goes on.
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `PRAGMA locking_mode=NORMAL`)
		var n int
		_ = conn.QueryRowContext(context.WithoutCancel(ctx), `SELECT COUNT(*) FROM sqlite_master`).Scan(&n)
	}()

	// The index keeps the words of deleted pages inside live segments, which
	// VACUUM copies as they are; rebuilding it from the pages table is what
	// drops them. It costs one pass over the pages, and compact runs with the
	// service stopped anyway.
	if _, err := conn.ExecContext(ctx, `INSERT INTO pages_fts(pages_fts) VALUES('rebuild')`); err != nil {
		return before, 0, fmt.Errorf("rebuild search index: %w", err)
	}
	// The rebuild went through the write-ahead log. Fold it into the file and
	// empty it, so that the log left beside the old file holds nothing: a log
	// that outlives the file it belonged to would be replayed into the new one.
	// A busy result means it could not finish, and the premise is gone.
	var busy, logPages, checkpointed int
	if err := conn.QueryRowContext(ctx,
		`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logPages, &checkpointed); err != nil {
		return before, 0, fmt.Errorf("checkpoint before compacting: %w", err)
	}
	if busy != 0 {
		return before, 0, fmt.Errorf("the write-ahead log could not be emptied (%d of %d pages folded in): another process is reading the database; stop the service first",
			checkpointed, logPages)
	}

	tmp := path + ".compact"
	_ = os.Remove(tmp)
	if _, err := conn.ExecContext(ctx, `VACUUM INTO '`+escapeSQLiteString(tmp)+`'`); err != nil {
		return before, 0, fmt.Errorf("vacuum into %s: %w", tmp, err)
	}

	verify, err := Open(tmp)
	if err != nil {
		return before, 0, fmt.Errorf("reopen compacted file: %w", err)
	}
	result, checkErr := QuickCheck(ctx, verify.Read)
	verify.Close()
	if checkErr != nil {
		return before, 0, checkErr
	}
	if result != "ok" {
		_ = os.Remove(tmp)
		return before, 0, fmt.Errorf("compacted file failed its integrity check: %s", result)
	}

	if info, statErr := os.Stat(tmp); statErr == nil {
		after = info.Size()
	}
	// The caller holds the original open, so replacing it is only safe as a
	// one-shot CLI operation — which is why compaction is not a background job.
	if err := os.Rename(tmp, path); err != nil {
		return before, after, fmt.Errorf("replace database: %w", err)
	}
	// What the old file left beside the path is not the new file's log.
	for _, side := range []string{path + "-wal", path + "-shm"} {
		if err := os.Remove(side); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return before, after, fmt.Errorf("remove the old file's %s: %w", filepath.Base(side), err)
		}
	}
	return before, after, nil
}

// lockExclusively takes the database's exclusive lock on conn and keeps it. A
// second process holding the file open, a running service above all, makes
// SQLite answer "database is locked" once the busy timeout is spent; that is
// turned into the instruction the operator needs.
func lockExclusively(ctx context.Context, conn *sql.Conn) error {
	refused := fmt.Errorf("another process has the database open: stop the service first (systemctl stop holzcloud) and run compact again")
	if _, err := conn.ExecContext(ctx, `PRAGMA locking_mode=EXCLUSIVE`); err != nil {
		return fmt.Errorf("lock the database: %w", err)
	}
	// The lock is taken at the next access, not at the pragma.
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return refused
	}
	if _, err := conn.ExecContext(ctx, `COMMIT`); err != nil {
		return fmt.Errorf("lock the database: %w", err)
	}
	return nil
}

// Maintain runs the periodic housekeeping: let SQLite update its statistics,
// fold the WAL back into the main file so it cannot grow without bound, and
// report the sizes an operator needs to see growth coming.
func Maintain(ctx context.Context, database *DB) error {
	if _, err := database.Write.ExecContext(ctx, `PRAGMA optimize`); err != nil {
		return fmt.Errorf("optimize: %w", err)
	}
	var busy, logPages, checkpointed int
	if err := database.Write.QueryRowContext(ctx,
		`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logPages, &checkpointed); err != nil {
		return fmt.Errorf("wal_checkpoint: %w", err)
	}

	stats, err := Stats(ctx, database)
	if err != nil {
		return err
	}
	slog.Info("database maintenance",
		"checkpoint_busy", busy,
		"db_size_bytes", stats.SizeBytes,
		"wal_size_bytes", stats.WALBytes,
		"page_count", stats.PageCount,
		"freelist_count", stats.FreelistCount,
	)
	return nil
}

// DBStats is the size information reported by /readyz and the maintenance job.
type DBStats struct {
	SizeBytes     int64
	WALBytes      int64
	PageCount     int64
	FreelistCount int64
}

// Stats reads the current database sizes.
func Stats(ctx context.Context, database *DB) (DBStats, error) {
	var s DBStats
	if err := database.Read.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&s.PageCount); err != nil {
		return s, fmt.Errorf("page_count: %w", err)
	}
	if err := database.Read.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&s.FreelistCount); err != nil {
		return s, fmt.Errorf("freelist_count: %w", err)
	}

	path, err := databasePath(ctx, database.Read)
	if err != nil {
		return s, err
	}
	if info, err := os.Stat(path); err == nil {
		s.SizeBytes = info.Size()
	}
	if info, err := os.Stat(path + "-wal"); err == nil {
		s.WALBytes = info.Size()
	}
	return s, nil
}

// databasePath asks SQLite where the main database actually lives, rather than
// reconstructing it from configuration.
func databasePath(ctx context.Context, db *sql.DB) (string, error) {
	rows, err := db.QueryContext(ctx, `PRAGMA database_list`)
	if err != nil {
		return "", fmt.Errorf("database_list: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var seq int
		var name, file string
		if err := rows.Scan(&seq, &name, &file); err != nil {
			return "", err
		}
		if name == "main" {
			return file, nil
		}
	}
	return "", fmt.Errorf("no main database in database_list")
}

// escapeSQLiteString escapes a value for a single-quoted SQL literal, needed
// because VACUUM INTO does not accept a bound parameter.
func escapeSQLiteString(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\'' {
			out = append(out, '\'')
		}
		out = append(out, s[i])
	}
	return string(out)
}

// PruneSnapshots keeps the newest keep pre-upgrade snapshots in dir and removes
// the rest, so a long-lived installation does not accumulate a copy of the
// database for every upgrade it has ever seen. justWritten, when not empty, is
// the snapshot the caller has just written and is about to cite as the way
// back: it is never removed and counts as one of the keep.
func PruneSnapshots(dir string, keep int, justWritten string) error {
	matches, err := filepath.Glob(filepath.Join(dir, "pre-upgrade-*.sqlite"))
	if err != nil {
		return fmt.Errorf("list snapshots: %w", err)
	}

	room := keep
	others := make([]string, 0, len(matches))
	for _, path := range matches {
		if justWritten != "" && filepath.Clean(path) == filepath.Clean(justWritten) {
			room--
			continue
		}
		others = append(others, path)
	}
	if room < 0 {
		room = 0
	}
	if len(others) <= room {
		return nil
	}

	// A name is pre-upgrade-<version>-<YYYYMMDD-HHMMSS>.sqlite. The version
	// comes first, so the order of the whole names is the order of the version
	// strings (v0.1.10 before v0.1.5, dev before v…), not of time: the order
	// is taken from the timestamp at the end alone.
	sort.SliceStable(others, func(i, j int) bool {
		si, sj := snapshotStamp(others[i]), snapshotStamp(others[j])
		if si != sj {
			return si < sj
		}
		return others[i] < others[j]
	})
	for _, path := range others[:len(others)-room] {
		if err := os.Remove(path); err != nil {
			slog.Warn("cannot remove old snapshot", "path", path, "err", err)
			continue
		}
		slog.Info("removed old pre-upgrade snapshot", "path", path)
	}
	return nil
}

// snapshotStamp returns the UTC timestamp at the end of a snapshot's name, or
// "" when the name carries none, which sorts such a file as the oldest.
func snapshotStamp(path string) string {
	const layout = "20060102-150405"
	base := filepath.Base(path)
	base = base[:len(base)-len(filepath.Ext(base))]
	if len(base) < len(layout) {
		return ""
	}
	stamp := base[len(base)-len(layout):]
	if _, err := time.Parse(layout, stamp); err != nil {
		return ""
	}
	return stamp
}
