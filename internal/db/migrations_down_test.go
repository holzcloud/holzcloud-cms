// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package db

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pressly/goose/v3"
)

// rollBackTheEnglishRename takes 00054 back down before a test rolls back an
// older migration, and it is not a convenience — without it these three tests
// cannot run at all.
//
// 00054 renames twenty-four columns and six indexes into English. Every down
// half written before it names its columns in German, because that is what they
// were called when it was written, and a released migration is never edited. So
// at head the German names do not exist and 00047's DROP INDEX
// idx_page_field_defs_kennung_oben finds nothing to drop.
//
// That is not a defect in either file. Rolling a single old migration back
// while newer ones stand is something only a test does; goose itself goes
// newest-first, and newest-first is exactly what this function restores. The
// tests below therefore do what an operator would do — take the top one off
// first — and then test the half they are about.
// rollBackTo takes off every migration above version.
//
// Never ApplyVersion(n, false) on its own for this. Rolling one migration out
// of the middle leaves goose with a database version higher than a migration it
// no longer has, and the next up refuses with "detected 1 missing (out-of-order)
// migration". The failure does not appear when the test is written — it appears
// when the NEXT migration is added, in a test that has nothing to do with it,
// and it has now happened twice in this file. A version named here means "and
// everything after it", which stays true.
func rollBackTo(t *testing.T, ctx context.Context, provider *goose.Provider, version int64) {
	t.Helper()
	if _, err := provider.DownTo(ctx, version); err != nil {
		t.Fatalf("rolling back to %d: %v", version, err)
	}
}

func rollBackTheEnglishRename(t *testing.T, ctx context.Context, provider *goose.Provider) {
	t.Helper()
	// Everything above 00053 comes off, not only 00054.
	//
	// Rolling back one migration out of the middle leaves goose with a database
	// version higher than a version it no longer has, and the next up refuses:
	// "detected 1 missing (out-of-order) migration". That is exactly what
	// happened when 00055 was added — this helper named a fixed version and
	// silently meant "the newest one". DownTo says what it means and keeps
	// meaning it after the next migration is written.
	rollBackTo(t, ctx, provider, englishRenameBase)
}

// englishRenameBase is the version just below 00054, the English column names.
// The rollback tests all start from the German shape, which is this one.
const englishRenameBase = 53

// TestMigration00047DownAndUp drives the backward half of 00047.
//
// Nothing else in the tree drives it — which is why it is the half that ships
// broken. The test lies in package db and not in package db_test, because it
// needs migrationProvider: RunMigrations knows only the way up.
//
// What is checked are the three places where the rollback can reach too far or
// not far enough: the DELETE condition may only hit fields of a snippet, the
// restored index has to have the shape from 00038 and not the one from 00029,
// and afterwards the migration has to go up again.
func TestMigration00047DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}

	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	rollBackTheEnglishRename(t, ctx, provider)

	res, err := database.Write.ExecContext(ctx,
		`INSERT INTO websites (name, description) VALUES ('Prüfsite', '')`)
	if err != nil {
		t.Fatalf("Website anlegen: %v", err)
	}
	websiteID, _ := res.LastInsertId()

	res, err = database.Write.ExecContext(ctx,
		`INSERT INTO snippets (website_id, key, name) VALUES ($1, 'kontakt', 'Kontakt')`, websiteID)
	if err != nil {
		t.Fatalf("Textbaustein anlegen: %v", err)
	}
	snippetID, _ := res.LastInsertId()

	// Two fields with the same key: one on the page, one on the snippet. That
	// both may stand side by side is the one half of the index pair; that the
	// rollback hits only the second is the other.
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO page_field_defs (website_id, kennung, beschriftung, art)
		 VALUES ($1, 'telefon', 'Telefon', 'text')`, websiteID); err != nil {
		t.Fatalf("Seitenfeld anlegen: %v", err)
	}
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO page_field_defs (website_id, snippet_id, kennung, beschriftung, art)
		 VALUES ($1, $2, 'telefon', 'Telefon', 'text')`, websiteID, snippetID); err != nil {
		t.Fatalf("Textbausteinfeld anlegen: %v", err)
	}

	// --- runter -------------------------------------------------------------
	if _, err := provider.ApplyVersion(ctx, 47, false); err != nil {
		t.Fatalf("roll 00047 back: %v", err)
	}

	var uebrig int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM page_field_defs`).Scan(&uebrig); err != nil {
		t.Fatalf("count fields: %v", err)
	}
	if uebrig != 1 {
		t.Fatalf("after the rollback %d fields are there, expected 1 (the page field only)", uebrig)
	}
	var key string
	if err := database.Read.QueryRowContext(ctx,
		`SELECT kennung FROM page_field_defs`).Scan(&key); err != nil {
		t.Fatalf("Feld lesen: %v", err)
	}
	if key != "telefon" {
		t.Errorf("remaining field = %q, expected \"telefon\"", key)
	}

	var indexSQL string
	if err := database.Read.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type='index' AND name='idx_page_field_defs_kennung_oben'`).
		Scan(&indexSQL); err != nil {
		t.Fatalf("Index lesen: %v", err)
	}
	if !strings.Contains(indexSQL, "block_type_id") {
		t.Errorf("wiederhergestellter Index = %q — ohne block_type_id ist das die Form aus 00029 "+
			"und damit eine Wanderung zu weit back", indexSQL)
	}
	if strings.Contains(indexSQL, "snippet_id") {
		t.Errorf("restored index = %q — snippet_id does not belong in it after the rollback", indexSQL)
	}

	// --- und wieder rauf ----------------------------------------------------
	if _, err := provider.ApplyVersion(ctx, 47, true); err != nil {
		t.Fatalf("00047 erneut anwenden: %v", err)
	}
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}

	var wieder string
	if err := database.Read.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type='index' AND name='idx_page_field_defs_key_snippet'`).
		Scan(&wieder); err != nil {
		t.Fatalf("snippet index after the trip back up: %v", err)
	}
	var leer string
	if err := database.Read.QueryRowContext(ctx,
		`SELECT fields FROM snippets WHERE id = $1`, snippetID).Scan(&leer); err != nil {
		t.Fatalf("snippets.fields after the trip back up: %v", err)
	}
	if leer != "" {
		t.Errorf("snippets.fields = %q, erwartet leer", leer)
	}
}

// TestMigration00048DownAndUp drives the backward half of 00048.
//
// For the same reason as above: nothing else in the tree drives it. And for a
// second — 00048 is a correction, and a correction restores the *wrong* state
// when it is rolled back. Whoever writes the Down by copying the new shape
// instead of the old takes nothing back at all; that is noticed nowhere,
// because both shapes are valid SQL and carry the same name. The test therefore
// reads the index text and not merely its presence.
func TestMigration00048DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}

	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	rollBackTheEnglishRename(t, ctx, provider)

	indexText := func(wo string) string {
		t.Helper()
		var sql string
		if err := database.Read.QueryRowContext(ctx,
			`SELECT sql FROM sqlite_master WHERE type='index' AND name='idx_page_field_defs_kennung_textbaustein'`).
			Scan(&sql); err != nil {
			t.Fatalf("%s: Textbaustein-Index lesen: %v", wo, err)
		}
		return sql
	}

	if got := indexText("nach oben"); !strings.Contains(got, "parent_id") {
		t.Fatalf("nach oben: Index = %q — ohne parent_id fallen die Unterfelder einer "+
			"Gruppe in den Namensraum der obersten Ebene", got)
	}

	// --- runter -------------------------------------------------------------
	if _, err := provider.ApplyVersion(ctx, 48, false); err != nil {
		t.Fatalf("roll 00048 back: %v", err)
	}
	zurueck := indexText("nach der Rücknahme")
	if strings.Contains(zurueck, "parent_id") {
		t.Errorf("nach der Rücknahme: Index = %q — die Rücknahme muss die Form aus "+
			"00047 wiederherstellen und nicht die eigene", zurueck)
	}
	if !strings.Contains(zurueck, "snippet_id") {
		t.Errorf("nach der Rücknahme: Index = %q — snippet_id gehört weiterhin hinein, "+
			"00047 hat den Index eingeführt", zurueck)
	}

	// --- und wieder rauf ----------------------------------------------------
	if _, err := provider.ApplyVersion(ctx, 48, true); err != nil {
		t.Fatalf("00048 erneut anwenden: %v", err)
	}
	if got := indexText("nach der Rückfahrt"); !strings.Contains(got, "parent_id") {
		t.Errorf("after the trip back up: index = %q, expected the narrower form with parent_id", got)
	}

	// And back to head, so the database this test leaves behind is the one every
	// other test starts from.
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
}

// TestMigration00049DownAndUp runs the down half of 00049.
//
// For the reason the two tests above already name: nothing else in the tree
// runs it, so it is the half that ships broken.
//
// 00049 is not a correction like 00048 and not an index swap like 00047 — it
// creates. Its rollback therefore cannot restore the wrong shape, but it can
// take away too little: a DROP TABLE without the DROP INDEX before it, or the
// other way round. The test therefore looks in sqlite_master for both and not
// merely for the table.
func TestMigration00049DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}

	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	rollBackTheEnglishRename(t, ctx, provider)

	// Counts what of 00049 currently stands in sqlite_master: the table and its
	// index. Two means there, one means half gone, zero means gone.
	present := func(where string) int {
		t.Helper()
		var n int
		if err := database.Read.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master
			  WHERE (type='table' AND name='csv_imports')
			     OR (type='index' AND name='idx_csv_imports_alter')`).Scan(&n); err != nil {
			t.Fatalf("%s: read sqlite_master: %v", where, err)
		}
		return n
	}

	if got := present("after the up"); got != 2 {
		t.Fatalf("after the up: %d of 2 objects from 00049 stand there (table and index)", got)
	}

	res, err := database.Write.ExecContext(ctx,
		`INSERT INTO users (email, password, role, created_at)
		 VALUES ('staging@example.com', 'hash', 'admin', '2026-01-01T00:00:00Z')`)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	userID, _ := res.LastInsertId()

	res, err = database.Write.ExecContext(ctx,
		`INSERT INTO websites (name, description) VALUES ('Test Site', '')`)
	if err != nil {
		t.Fatalf("create website: %v", err)
	}
	websiteID, _ := res.LastInsertId()

	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO csv_imports (token_hash, user_id, website_id, modus, daten, erstellt_am)
		 VALUES ('abc', $1, $2, 'bestehend', $3, '2026-01-01T00:00:00Z')`,
		userID, websiteID, []byte("Title\nChair\n")); err != nil {
		t.Fatalf("create staging row: %v", err)
	}

	var rows int
	if err := database.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM csv_imports`).Scan(&rows); err != nil {
		t.Fatalf("count stagings: %v", err)
	}
	if rows != 1 {
		t.Fatalf("before the rollback %d stagings stand there, expected 1", rows)
	}

	// --- down ---------------------------------------------------------------
	if _, err := provider.ApplyVersion(ctx, 49, false); err != nil {
		t.Fatalf("roll 00049 back: %v", err)
	}
	if got := present("after the rollback"); got != 0 {
		t.Errorf("after the rollback %d objects from 00049 still stand there, expected 0 — "+
			"the rollback must take index and table, not just one of the two", got)
	}

	// --- and back up again ---------------------------------------------------
	if _, err := provider.ApplyVersion(ctx, 49, true); err != nil {
		t.Fatalf("apply 00049 again: %v", err)
	}
	if got := present("after the trip back up"); got != 2 {
		t.Errorf("after the trip back up: %d of 2 objects from 00049 stand there", got)
	}
	if err := database.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM csv_imports`).Scan(&rows); err != nil {
		t.Fatalf("count stagings after the trip back up: %v", err)
	}
	if rows != 0 {
		t.Errorf("after the trip back up %d stagings stand there, expected 0 — the table is new", rows)
	}

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
}

// TestMigration00050DownAndUp runs the down half of 00050.
//
// For the reason the three tests above already name: nothing else in the tree
// runs a down half, so it is the half that ships broken.
//
// 00050 creates and changes nothing, so — like 00049 and unlike the index swaps
// 00047 and 00048 — its rollback cannot restore the wrong shape. What it can do
// is take away too little, and it has three chances to: an index left standing,
// a child table left standing, or a parent dropped before its child. The test
// therefore counts all three objects in sqlite_master rather than looking for
// the parent table alone.
func TestMigration00050DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}

	// Counts what of 00050 currently stands in sqlite_master: the two tables and
	// the index. Three means all there, one or two means half gone, zero means
	// gone.
	present := func(where string) int {
		t.Helper()
		var n int
		if err := database.Read.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master
			  WHERE (type='table' AND name='albums')
			     OR (type='table' AND name='album_items')
			     OR (type='index' AND name='idx_album_items_album_sort')`).Scan(&n); err != nil {
			t.Fatalf("%s: read sqlite_master: %v", where, err)
		}
		return n
	}

	if got := present("after the up"); got != 3 {
		t.Fatalf("after the up: %d of 3 objects from 00050 stand there (two tables and one index)", got)
	}

	res, err := database.Write.ExecContext(ctx,
		`INSERT INTO websites (name, description) VALUES ('Test Site', '')`)
	if err != nil {
		t.Fatalf("create website: %v", err)
	}
	websiteID, _ := res.LastInsertId()

	res, err = database.Write.ExecContext(ctx,
		`INSERT INTO media (website_id, filename, original_name, mime_type, size_bytes)
		 VALUES ($1, 'bench.jpg', 'bench.jpg', 'image/jpeg', 1024)`, websiteID)
	if err != nil {
		t.Fatalf("create media row: %v", err)
	}
	mediaID, _ := res.LastInsertId()

	res, err = database.Write.ExecContext(ctx,
		`INSERT INTO albums (website_id, slug, name) VALUES ($1, 'workshop', 'Workshop')`, websiteID)
	if err != nil {
		t.Fatalf("create album: %v", err)
	}
	albumID, _ := res.LastInsertId()

	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO album_items (album_id, media_id, alt, caption, sort_order)
		 VALUES ($1, $2, 'A bench', 'Oak, 2024', 0)`, albumID, mediaID); err != nil {
		t.Fatalf("create picture row: %v", err)
	}

	countIn := func(where, table string) int {
		t.Helper()
		var n int
		if err := database.Read.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM `+table).Scan(&n); err != nil {
			t.Fatalf("%s: count %s: %v", where, table, err)
		}
		return n
	}

	if n := countIn("before the rollback", "albums"); n != 1 {
		t.Fatalf("before the rollback %d albums stand there, expected 1", n)
	}
	if n := countIn("before the rollback", "album_items"); n != 1 {
		t.Fatalf("before the rollback %d picture rows stand there, expected 1", n)
	}

	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}

	// --- down ---------------------------------------------------------------
	if _, err := provider.ApplyVersion(ctx, 50, false); err != nil {
		t.Fatalf("roll 00050 back: %v", err)
	}
	if got := present("after the rollback"); got != 0 {
		t.Errorf("after the rollback %d objects from 00050 still stand there, expected 0 — "+
			"the rollback must take the index, the child table and the parent, not some of the three", got)
	}

	// --- and back up again ---------------------------------------------------
	if _, err := provider.ApplyVersion(ctx, 50, true); err != nil {
		t.Fatalf("apply 00050 again: %v", err)
	}
	if got := present("after the trip back up"); got != 3 {
		t.Errorf("after the trip back up: %d of 3 objects from 00050 stand there", got)
	}
	if n := countIn("after the trip back up", "albums"); n != 0 {
		t.Errorf("after the trip back up %d albums stand there, expected 0 — the table is new", n)
	}
	if n := countIn("after the trip back up", "album_items"); n != 0 {
		t.Errorf("after the trip back up %d picture rows stand there, expected 0 — "+
			"a picture row that outlived its album would be an orphan the cascade should have taken", n)
	}

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
}

// TestMigration00054DownAndUp runs the down half of 00054.
//
// For the reason the four tests above already name: nothing else in the tree
// runs a down half, so it is the half that ships broken. 00054 has two extra
// ways to ship broken that none of them has.
//
// The first is that it renames rather than creates, so its rollback can restore
// the wrong *name* and nothing would notice — every name is valid SQL and the
// table keeps working either way. The test therefore reads the column list out
// of the schema in both directions instead of asking whether the table is
// there.
//
// The second is that it rebuilds six indexes by hand, and one of them is the
// snippet index that 00048 exists to correct. Copying 00047's wider form into
// 00054 would silently undo 00048 — two migrations later, in a file that is
// nominally about spelling. So the down half is checked for the *narrower* form
// with parent_id, which is the one that must come back.
func TestMigration00054DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}

	columns := func(where, table string) map[string]bool {
		t.Helper()
		rows, err := database.Read.QueryContext(ctx, `SELECT name FROM pragma_table_info($1)`, table)
		if err != nil {
			t.Fatalf("%s: read columns of %s: %v", where, table, err)
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				t.Fatalf("%s: scan column of %s: %v", where, table, err)
			}
			out[n] = true
		}
		return out
	}

	// --- at head, everything is English -------------------------------------
	defs := columns("after the up", "page_field_defs")
	for _, want := range []string{
		"key", "label", "kind", "required", "hint", "choices",
		"applies_to", "condition", "display", "max_values", "range_min", "range_max",
	} {
		if !defs[want] {
			t.Errorf("after the up page_field_defs has no column %q", want)
		}
	}
	for _, gone := range []string{
		"kennung", "beschriftung", "art", "pflicht", "hinweis", "auswahl",
		"gilt_fuer", "bedingung", "darstellung", "max_werte", "min_wert", "max_wert",
	} {
		if defs[gone] {
			t.Errorf("after the up page_field_defs still has the German column %q", gone)
		}
	}

	// pages is the one table where the German name does NOT become `kind`: the
	// English `kind` has been taken since 00014 and means page-or-post. Both
	// must stand, side by side, or the rename has collapsed two questions into
	// one column.
	pages := columns("after the up", "pages")
	if !pages["kind"] || !pages["content_kind"] {
		t.Errorf("after the up pages has kind=%v content_kind=%v — both are needed: "+
			"kind is page-or-post since 00014, content_kind is the website's own kind",
			pages["kind"], pages["content_kind"])
	}
	if pages["art"] {
		t.Errorf("after the up pages still has the German column art")
	}

	// --- a row written before the rollback, read after the trip back up ------
	websiteID := mustExec(t, database.Write,
		`INSERT INTO websites (name, description) VALUES ('Rename Site', '')`)
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO page_field_defs (website_id, key, label, kind, hint, choices, applies_to)
		 VALUES ($1, 'preis', 'Preis', 'zahl', 'in Euro', '', 'beides')`, websiteID); err != nil {
		t.Fatalf("create field def: %v", err)
	}

	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}

	// --- down ---------------------------------------------------------------
	if _, err := provider.ApplyVersion(ctx, 54, false); err != nil {
		t.Fatalf("roll 00054 back: %v", err)
	}

	back := columns("after the rollback", "page_field_defs")
	for _, want := range []string{"kennung", "beschriftung", "art", "pflicht", "hinweis", "auswahl", "gilt_fuer"} {
		if !back[want] {
			t.Errorf("after the rollback page_field_defs has no column %q — a rollback that "+
				"leaves the new name in place has rolled nothing back, and every name here "+
				"is valid SQL either way", want)
		}
	}
	if back["key"] || back["label"] {
		t.Errorf("after the rollback page_field_defs still carries English names")
	}
	if p := columns("after the rollback", "pages"); !p["art"] || p["content_kind"] {
		t.Errorf("after the rollback pages has art=%v content_kind=%v, expected true/false", p["art"], p["content_kind"])
	}

	// The value is still there and still says what it said. A rename cannot lose
	// a row, and this asserts that the rollback really was a rename and not a
	// rebuild that dropped one.
	var label, art string
	if err := database.Read.QueryRowContext(ctx,
		`SELECT beschriftung, art FROM page_field_defs WHERE kennung = 'preis'`).Scan(&label, &art); err != nil {
		t.Fatalf("read the field back under its German names: %v", err)
	}
	if label != "Preis" || art != "zahl" {
		t.Errorf("after the rollback the row reads %q/%q, expected \"Preis\"/\"zahl\"", label, art)
	}

	// 00048's correction must survive a trip through 00054 in both directions.
	var snippetIndex string
	if err := database.Read.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type='index' AND name='idx_page_field_defs_kennung_textbaustein'`).
		Scan(&snippetIndex); err != nil {
		t.Fatalf("read the snippet index after the rollback: %v", err)
	}
	if !strings.Contains(snippetIndex, "parent_id") {
		t.Errorf("after the rollback the snippet index = %q — without parent_id this is "+
			"00047's wider form, and 00054 has silently undone the correction 00048 exists to make",
			snippetIndex)
	}

	// --- and back up again ---------------------------------------------------
	if _, err := provider.ApplyVersion(ctx, 54, true); err != nil {
		t.Fatalf("apply 00054 again: %v", err)
	}
	again := columns("after the trip back up", "page_field_defs")
	if !again["key"] || again["kennung"] {
		t.Errorf("after the trip back up page_field_defs has key=%v kennung=%v", again["key"], again["kennung"])
	}
	var labelAgain string
	if err := database.Read.QueryRowContext(ctx,
		`SELECT label FROM page_field_defs WHERE key = 'preis'`).Scan(&labelAgain); err != nil {
		t.Fatalf("read the field after the trip back up: %v", err)
	}
	if labelAgain != "Preis" {
		t.Errorf("after the trip back up the row reads %q, expected \"Preis\"", labelAgain)
	}
	if err := database.Read.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type='index' AND name='idx_page_field_defs_key_snippet'`).
		Scan(&snippetIndex); err != nil {
		t.Fatalf("read the snippet index after the trip back up: %v", err)
	}
	if !strings.Contains(snippetIndex, "parent_id") {
		t.Errorf("after the trip back up the snippet index = %q, expected 00048's narrower form", snippetIndex)
	}
}

// TestMigration00055DownAndUp drives the backward half of 00055.
//
// Its Down cannot be lossless — nothing else in the schema can hold an
// operator's own wording — so what is checked is that it says so by doing
// exactly that and no more: the table goes, the website stays, and the way up
// works afterwards.
func TestMigration00055DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}

	res, err := database.Write.ExecContext(ctx,
		`INSERT INTO websites (name, description) VALUES ('Hofladen', '')`)
	if err != nil {
		t.Fatalf("creating a website: %v", err)
	}
	websiteID, _ := res.LastInsertId()
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO theme_wording (website_id, locale, key, value, updated_at)
		 VALUES ($1, 'de', 'Cart', 'Korb', '2026-09-13T00:00:00Z')`, websiteID); err != nil {
		t.Fatalf("storing a word: %v", err)
	}

	// --- down ---------------------------------------------------------------
	rollBackTo(t, ctx, provider, 54)

	var tables int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='theme_wording'`).
		Scan(&tables); err != nil {
		t.Fatalf("looking for the table: %v", err)
	}
	if tables != 0 {
		t.Error("theme_wording survived its own rollback")
	}

	// The website is not the wording's. Dropping the one must not touch the
	// other, and a Down that took the site with it would be a catastrophe
	// nobody would find until they tried it.
	var websites int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM websites WHERE id = ?`, websiteID).Scan(&websites); err != nil {
		t.Fatalf("looking for the website: %v", err)
	}
	if websites != 1 {
		t.Fatal("the rollback took the website with it")
	}

	// --- and up again -------------------------------------------------------
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO theme_wording (website_id, locale, key, value, updated_at)
		 VALUES ($1, 'de', 'Cart', 'Merkliste', '2026-09-13T00:00:00Z')`, websiteID); err != nil {
		t.Fatalf("the table does not take a row after the trip back up: %v", err)
	}

	// The index comes back with it. Without the DROP INDEX in Down the second
	// up fails on a name that already exists; with it and without the CREATE,
	// nothing says so until a slow query.
	var indexes int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type='index' AND name='idx_theme_wording_website'`).
		Scan(&indexes); err != nil {
		t.Fatalf("looking for the index: %v", err)
	}
	if indexes != 1 {
		t.Error("the index did not come back with the table")
	}
}

// TestMigration00056DownAndUp drives the backward half of 00056.
//
// A one-column migration, and the thing worth checking is not the column: it is
// that a website switched on keeps everything else when the switch goes away
// again. SQLite's DROP COLUMN rewrites the table, and a rewrite that lost a row
// would take every website with it.
func TestMigration00056DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}

	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO websites (name, description, notify_email, confirm_senders)
		 VALUES ('Hofladen', '', 'betrieb@example.test', 1)`); err != nil {
		t.Fatalf("creating a website: %v", err)
	}

	rollBackTo(t, ctx, provider, 55)

	var columns int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('websites') WHERE name = 'confirm_senders'`).
		Scan(&columns); err != nil {
		t.Fatalf("looking for the column: %v", err)
	}
	if columns != 0 {
		t.Error("confirm_senders survived its own rollback")
	}

	// The website is still there, with the settings that have nothing to do
	// with this column.
	var notify string
	if err := database.Read.QueryRowContext(ctx,
		`SELECT notify_email FROM websites WHERE name = 'Hofladen'`).Scan(&notify); err != nil {
		t.Fatalf("the website did not survive the rollback: %v", err)
	}
	if notify != "betrieb@example.test" {
		t.Errorf("notify_email = %q after the rollback", notify)
	}

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	// And it comes back off: a website that had it switched on before the
	// rollback is switched off afterwards, because the column carried the only
	// record of it. The default is the safe direction — nothing is sent to
	// anybody until somebody says so again.
	var on int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT confirm_senders FROM websites WHERE name = 'Hofladen'`).Scan(&on); err != nil {
		t.Fatalf("the column did not come back: %v", err)
	}
	if on != 0 {
		t.Errorf("confirm_senders = %d after the trip; the default is the safe direction", on)
	}
}

// TestMigration00062DownAndUp drives the backward half of 00062: the values
// table goes, the website stays, and on the way back up the unique pair the
// per-request read and the store's ErrKeyTaken both stand on is there again.
func TestMigration00062DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}

	res, err := database.Write.ExecContext(ctx,
		`INSERT INTO websites (name, description) VALUES ('Hofladen', '')`)
	if err != nil {
		t.Fatalf("creating a website: %v", err)
	}
	websiteID, _ := res.LastInsertId()
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO site_values (website_id, key, value) VALUES ($1, 'version', '0.1.5')`, websiteID); err != nil {
		t.Fatalf("storing a value: %v", err)
	}

	// --- down ---------------------------------------------------------------
	rollBackTo(t, ctx, provider, 61)

	var tables int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='site_values'`).
		Scan(&tables); err != nil {
		t.Fatalf("looking for the table: %v", err)
	}
	if tables != 0 {
		t.Error("site_values survived its own rollback")
	}
	var websites int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM websites WHERE id = ?`, websiteID).Scan(&websites); err != nil {
		t.Fatalf("looking for the website: %v", err)
	}
	if websites != 1 {
		t.Fatal("the rollback took the website with it")
	}

	// --- and up again -------------------------------------------------------
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO site_values (website_id, key, value) VALUES ($1, 'version', '0.1.6')`, websiteID); err != nil {
		t.Fatalf("the table does not take a row after the trip back up: %v", err)
	}
	_, err = database.Write.ExecContext(ctx,
		`INSERT INTO site_values (website_id, key, value) VALUES ($1, 'version', '0.1.7')`, websiteID)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unique") {
		t.Errorf("a second row for the same website and key = %v; want a unique violation", err)
	}
}

// TestMigration00063DownAndUp drives the legal frameworks column down and up.
func TestMigration00063DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}

	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO websites (name, description, city, legal_frameworks)
		 VALUES ('Hofladen', '', 'Chur', 'us')`); err != nil {
		t.Fatalf("creating a website: %v", err)
	}

	rollBackTo(t, ctx, provider, 62)

	var columns int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('websites') WHERE name = 'legal_frameworks'`).
		Scan(&columns); err != nil {
		t.Fatalf("looking for the column: %v", err)
	}
	if columns != 0 {
		t.Error("legal_frameworks survived its own rollback")
	}
	var city string
	if err := database.Read.QueryRowContext(ctx,
		`SELECT city FROM websites WHERE name = 'Hofladen'`).Scan(&city); err != nil {
		t.Fatalf("the website did not survive the rollback: %v", err)
	}
	if city != "Chur" {
		t.Errorf("city = %q after the rollback", city)
	}

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	// The column carried the only record of the choice, so the website comes
	// back with the default every existing website got the first time.
	var set string
	if err := database.Read.QueryRowContext(ctx,
		`SELECT legal_frameworks FROM websites WHERE name = 'Hofladen'`).Scan(&set); err != nil {
		t.Fatalf("the column did not come back: %v", err)
	}
	if set != "eu,ch" {
		t.Errorf("legal_frameworks = %q after the trip, want eu,ch", set)
	}
	if _, err := database.Write.ExecContext(ctx,
		`UPDATE websites SET legal_frameworks = 'EU' WHERE name = 'Hofladen'`); err == nil {
		t.Error("the CHECK did not come back: 'EU' was stored")
	}
}

// TestMigration00064DownAndUp drives privacy_requests down and up again, and
// checks the two rules the table carries beside its lengths: a request must
// say something, and a website's requests go with the website.
func TestMigration00064DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	tableExists := func() bool {
		var n int
		if err := database.Read.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'privacy_requests'`).
			Scan(&n); err != nil {
			t.Fatalf("looking for the table: %v", err)
		}
		return n == 1
	}
	if !tableExists() {
		t.Fatal("privacy_requests is not there after the migrations")
	}

	rollBackTo(t, ctx, provider, 63)
	if tableExists() {
		t.Error("privacy_requests survived its own rollback")
	}
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	if !tableExists() {
		t.Fatal("privacy_requests did not come back")
	}

	res, err := database.Write.ExecContext(ctx,
		`INSERT INTO websites (name, description) VALUES ('Hofladen', '')`)
	if err != nil {
		t.Fatalf("creating a website: %v", err)
	}
	site, _ := res.LastInsertId()

	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO privacy_requests (website_id, kind, name, email, note, gpc)
		 VALUES (?, 'optout', '', '', '', 0)`, site); err == nil {
		t.Error("a request with no name, no address and no signal was stored")
	}
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO privacy_requests (website_id, kind, gpc) VALUES (?, 'optout', 1)`, site); err != nil {
		t.Errorf("a request carried by the signal alone was refused: %v", err)
	}

	// Past the 24 months that 00065 keeps a website for, so the delete below
	// is about this table's cascade and not about that trigger.
	if _, err := database.Write.ExecContext(ctx,
		`UPDATE privacy_requests SET created_at = '2020-01-01T00:00:00Z' WHERE website_id = ?`, site); err != nil {
		t.Fatalf("backdating: %v", err)
	}
	if _, err := database.Write.ExecContext(ctx, `DELETE FROM websites WHERE id = ?`, site); err != nil {
		t.Fatalf("deleting the website: %v", err)
	}
	var left int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM privacy_requests WHERE website_id = ?`, site).Scan(&left); err != nil {
		t.Fatalf("counting: %v", err)
	}
	if left != 0 {
		t.Errorf("%d requests outlived their website (ON DELETE CASCADE)", left)
	}
}

// TestMigration00065DownAndUp drives the trigger that keeps a website with
// recent privacy requests: it refuses the delete, its rollback lets the
// delete through, and it comes back.
func TestMigration00065DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	site := func() int64 {
		res, err := database.Write.ExecContext(ctx, `INSERT INTO websites (name, description) VALUES ('Hofladen', '')`)
		if err != nil {
			t.Fatalf("creating a website: %v", err)
		}
		id, _ := res.LastInsertId()
		if _, err := database.Write.ExecContext(ctx,
			`INSERT INTO privacy_requests (website_id, kind, name) VALUES (?, 'optout', 'Ada')`, id); err != nil {
			t.Fatalf("a request: %v", err)
		}
		return id
	}

	kept := site()
	if _, err := database.Write.ExecContext(ctx, `DELETE FROM websites WHERE id = ?`, kept); err == nil {
		t.Error("a website with a request of today was deleted")
	}

	rollBackTo(t, ctx, provider, 64)
	gone := site()
	if _, err := database.Write.ExecContext(ctx, `DELETE FROM websites WHERE id = ?`, gone); err != nil {
		t.Errorf("without the trigger the delete was refused: %v", err)
	}

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	if _, err := database.Write.ExecContext(ctx, `DELETE FROM websites WHERE id = ?`, kept); err == nil {
		t.Error("the trigger did not come back")
	}
}

// TestMigration00066DownAndUp takes the four address indexes of the privacy
// search off and puts them back. Indexes only: no row changes either way.
func TestMigration00066DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	indexes := []string{"orders_by_email", "form_messages_by_email", "outbox_by_recipient", "privacy_requests_by_email"}
	present := func() int {
		n := 0
		for _, name := range indexes {
			var count int
			if err := database.Read.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&count); err != nil {
				t.Fatalf("sqlite_master: %v", err)
			}
			n += count
		}
		return n
	}

	if got := present(); got != len(indexes) {
		t.Fatalf("%d of the %d indexes after the migrations", got, len(indexes))
	}
	rollBackTo(t, ctx, provider, 65)
	if got := present(); got != 0 {
		t.Errorf("%d indexes left after rolling back to 00065, want none", got)
	}
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	if got := present(); got != len(indexes) {
		t.Errorf("%d of the %d indexes after the trip back up", got, len(indexes))
	}
}

// TestMigration00067DownAndUp takes the three columns of the § 7101 record —
// manner, outcome, basis — off privacy_requests and puts them back. The rows
// stay either way: they are the record.
func TestMigration00067DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	columns := func() map[string]bool {
		rows, err := database.Read.QueryContext(ctx, `SELECT name FROM pragma_table_info('privacy_requests')`)
		if err != nil {
			t.Fatalf("table_info: %v", err)
		}
		defer rows.Close()
		got := map[string]bool{}
		for rows.Next() {
			var name string
			if err := rows.Scan(&name); err != nil {
				t.Fatalf("scan: %v", err)
			}
			got[name] = true
		}
		return got
	}
	count := func() int {
		var n int
		if err := database.Read.QueryRowContext(ctx, `SELECT COUNT(*) FROM privacy_requests`).Scan(&n); err != nil {
			t.Fatalf("count: %v", err)
		}
		return n
	}
	res, err := database.Write.ExecContext(ctx, `INSERT INTO websites (name, description) VALUES ('Hofladen', '')`)
	if err != nil {
		t.Fatalf("creating a website: %v", err)
	}
	site, _ := res.LastInsertId()
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO privacy_requests (website_id, kind, email, manner, outcome, basis)
		 VALUES (?, 'access', 'ada@example.com', 'post', 'refused', 'not the person')`, site); err != nil {
		t.Fatalf("a request with an answer: %v", err)
	}
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO privacy_requests (website_id, kind, email, manner) VALUES (?, 'access', 'bea@example.com', 'fax')`, site); err == nil {
		t.Error("the table took manner fax")
	}
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO privacy_requests (website_id, kind, email, outcome) VALUES (?, 'access', 'bea@example.com', 'maybe')`, site); err == nil {
		t.Error("the table took outcome maybe")
	}

	rollBackTo(t, ctx, provider, 66)
	cols := columns()
	for _, name := range []string{"manner", "outcome", "basis"} {
		if cols[name] {
			t.Errorf("column %s left after rolling back to 00066", name)
		}
	}
	if n := count(); n != 1 {
		t.Errorf("%d rows after rolling back; want the one kept", n)
	}
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO privacy_requests (website_id, kind, name) VALUES (?, 'optout', 'Cleo')`, site); err != nil {
		t.Fatalf("a request without the columns: %v", err)
	}

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	var manner, outcome, basis string
	if err := database.Read.QueryRowContext(ctx,
		`SELECT manner, outcome, basis FROM privacy_requests WHERE name = 'Cleo'`).Scan(&manner, &outcome, &basis); err != nil {
		t.Fatalf("read back: %v", err)
	}
	if manner != "form" || outcome != "" || basis != "" {
		t.Errorf("defaults after the trip up: %q %q %q; want form, nothing, nothing", manner, outcome, basis)
	}
	if n := count(); n != 2 {
		t.Errorf("%d rows after the trip up; want 2", n)
	}
}

// TestMigration00068DownAndUp takes the retention tables, the two order
// columns and the installation's "retention since" off and puts them back.
func TestMigration00068DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	tables := []string{"retention_periods", "retention_runs", "retention_deletions"}
	tablesPresent := func() int {
		n := 0
		for _, name := range tables {
			var count int
			if err := database.Read.QueryRowContext(ctx,
				`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&count); err != nil {
				t.Fatalf("sqlite_master: %v", err)
			}
			n += count
		}
		return n
	}
	orderColumns := func() int {
		var n int
		if err := database.Read.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pragma_table_info('orders') WHERE name IN ('erased_at', 'retain_until')`).Scan(&n); err != nil {
			t.Fatalf("table_info: %v", err)
		}
		return n
	}
	since := func() int {
		var n int
		if err := database.Read.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM app_settings WHERE key = 'retention.since' AND value <> ''`).Scan(&n); err != nil {
			t.Fatalf("app_settings: %v", err)
		}
		return n
	}

	if got := tablesPresent(); got != len(tables) {
		t.Fatalf("%d of the %d retention tables after the migrations", got, len(tables))
	}
	if got := orderColumns(); got != 2 {
		t.Fatalf("%d of the two order columns after the migrations", got)
	}
	if got := since(); got != 1 {
		t.Fatalf("retention.since is not set after the migrations")
	}
	res, err := database.Write.ExecContext(ctx, `INSERT INTO websites (name, description) VALUES ('Hofladen', '')`)
	if err != nil {
		t.Fatalf("creating a website: %v", err)
	}
	site, _ := res.LastInsertId()
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO retention_periods (website_id, kind, months) VALUES (?, 'form_submission', 6)`, site); err != nil {
		t.Fatalf("a period: %v", err)
	}
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO retention_periods (website_id, kind, months) VALUES (?, 'logs', 6)`, site); err == nil {
		t.Error("the table took a period of kind logs, which journald keeps and nobody here can change")
	}
	if _, err := database.Write.ExecContext(ctx,
		`INSERT INTO retention_periods (website_id, kind, months) VALUES (?, 'request', 0)`, site); err == nil {
		t.Error("the table took a period of 0 months")
	}

	rollBackTo(t, ctx, provider, 67)
	if got := tablesPresent(); got != 0 {
		t.Errorf("%d retention tables left after rolling back to 00067, want none", got)
	}
	if got := orderColumns(); got != 0 {
		t.Errorf("%d order columns left after rolling back to 00067, want none", got)
	}
	if got := since(); got != 0 {
		t.Error("retention.since left after rolling back to 00067")
	}

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	if got := tablesPresent(); got != len(tables) {
		t.Errorf("%d of the %d retention tables after the trip back up", got, len(tables))
	}
	if got := orderColumns(); got != 2 {
		t.Errorf("%d of the two order columns after the trip back up", got)
	}
	if got := since(); got != 1 {
		t.Error("retention.since is not set after the trip back up")
	}
}

// TestMigration00069DownAndUp gives every file the shipped contact form named
// before the column existed to that plugin, leaves the operator's own files
// and a file two plugins name to nobody, and takes the column off and back.
func TestMigration00069DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	rollBackTo(t, ctx, provider, 68)

	exec := func(query string, args ...any) int64 {
		t.Helper()
		res, err := database.Write.ExecContext(ctx, query, args...)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	a := exec(`INSERT INTO websites (name, description) VALUES ('A', '')`)
	b := exec(`INSERT INTO websites (name, description) VALUES ('B', '')`)
	for _, id := range []string{"kontaktformular", "anderes"} {
		exec(`INSERT INTO plugins (id, name, version, manifest, sha256, installed_at, updated_at)
			VALUES ($1, $1, '1.0.0', '{}', '', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, id)
	}
	file := func(websiteID int64, name string) int64 {
		return exec(`INSERT INTO media (website_id, filename, original_name, mime_type, size_bytes)
			VALUES ($1, $2, $2, 'application/pdf', 4)`, websiteID, name)
	}
	attachment := file(a, "brief.pdf")
	logo := file(a, "logo.png")
	shared := file(a, "geteilt.pdf")
	elsewhere := file(b, "fremd.pdf")
	message := func(pluginID string, websiteID int64, key string, mediaID int64) {
		exec(`INSERT INTO plugin_store (plugin_id, website_id, key, value, updated_at)
			VALUES ($1, $2, $3, json_object('anhaenge', json_array(json_object('medien_id', $4))), '2026-01-01T00:00:00Z')`,
			pluginID, websiteID, key, mediaID)
	}
	message("kontaktformular", a, "nachricht:1", attachment)
	message("kontaktformular", a, "nachricht:2", shared)
	message("anderes", a, "x:1", shared)
	// Website A's plugin names website B's file: B's file is nobody's.
	message("kontaktformular", a, "nachricht:3", elsewhere)
	exec(`INSERT INTO plugin_store (plugin_id, website_id, key, value, updated_at)
		VALUES ('kontaktformular', $1, 'kaputt', 'not json', '2026-01-01T00:00:00Z')`, a)

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations with the column: %v", err)
	}
	owner := func(id int64) string {
		var s string
		if err := database.Read.QueryRowContext(ctx, `SELECT owner_plugin FROM media WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatalf("owner_plugin: %v", err)
		}
		return s
	}
	for id, want := range map[int64]string{attachment: "kontaktformular", logo: "", shared: "", elsewhere: ""} {
		if got := owner(id); got != want {
			t.Errorf("media %d belongs to %q, want %q", id, got, want)
		}
	}

	rollBackTo(t, ctx, provider, 68)
	var n int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('media') WHERE name = 'owner_plugin'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("owner_plugin after rolling back to 00068: %d, %v", n, err)
	}
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	if got := owner(attachment); got != "kontaktformular" {
		t.Errorf("after the trip back up the attachment belongs to %q", got)
	}
}

// TestMigration00071DownAndUp puts two pages through the change of the search
// index from the page source to a column of its own, and keeps the external
// content index honest at every step: up, a rewrite of the text, a delete, the
// way back down and up again. An FTS5 index that is told to forget text it
// never held does not complain until a search returns the wrong page, so every
// step ends with the index's own integrity-check.
func TestMigration00071DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	rollBackTo(t, ctx, provider, 70)

	exec := func(query string, args ...any) int64 {
		t.Helper()
		res, err := database.Write.ExecContext(ctx, query, args...)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	check := func(when string) {
		t.Helper()
		if _, err := database.Write.ExecContext(ctx,
			`INSERT INTO pages_fts(pages_fts, rank) VALUES('integrity-check', 1)`); err != nil {
			t.Fatalf("pages_fts integrity-check %s: %v", when, err)
		}
	}
	// found lists the slugs a MATCH on the index returns for a word.
	found := func(word string) []string {
		t.Helper()
		rows, err := database.Read.QueryContext(ctx,
			`SELECT p.slug FROM pages_fts JOIN pages p ON p.id = pages_fts.rowid
			  WHERE pages_fts MATCH $1 ORDER BY p.id`, word)
		if err != nil {
			t.Fatalf("MATCH %q: %v", word, err)
		}
		defer rows.Close()
		var slugs []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			slugs = append(slugs, s)
		}
		return slugs
	}
	columns := func() int {
		t.Helper()
		var n int
		if err := database.Read.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pragma_table_info('pages') WHERE name IN ('search_text', 'search_rev')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	triggers := func() int {
		t.Helper()
		var n int
		if err := database.Read.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'trigger'
			  AND name IN ('pages_fts_insert', 'pages_fts_delete', 'pages_fts_update')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	same := func(got []string, want ...string) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	site := exec(`INSERT INTO websites (name, description) VALUES ('A', '')`)
	if columns() != 0 {
		t.Fatalf("the columns exist at 00070")
	}
	first := exec(`INSERT INTO pages (website_id, title, slug, content_markdown, content_html, status)
		VALUES ($1, 'Eins', 'eins', 'Sichtbar zqxvisible <!-- zqxcomment -->', '<p>Sichtbar zqxvisible</p>', 'published')`, site)
	second := exec(`INSERT INTO pages (website_id, title, slug, content_markdown, content_html, status)
		VALUES ($1, 'Zwei', 'zwei', 'Anderes zqxother', '<p>Anderes zqxother</p>', 'published')`, site)

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	if got := columns(); got != 2 {
		t.Fatalf("search_text and search_rev: %d of 2 columns after Up", got)
	}
	var text string
	var rev int
	if err := database.Read.QueryRowContext(ctx,
		`SELECT search_text, search_rev FROM pages WHERE id = $1`, first).Scan(&text, &rev); err != nil {
		t.Fatal(err)
	}
	if text != "Sichtbar zqxvisible <!-- zqxcomment -->" || rev != 0 {
		t.Errorf("after Up search_text = %q, search_rev = %d; want the source and 0", text, rev)
	}
	// Transitional: still found by its source until the backfill has run.
	if got := found("zqxcomment"); !same(got, "eins") {
		t.Errorf("after Up the transitional search finds %v for the comment word; want [eins]", got)
	}
	check("after Up")

	// What the backfill and an ordinary save do: an UPDATE, with the triggers.
	exec(`UPDATE pages SET search_text = 'Sichtbar zqxvisible', search_rev = 1 WHERE id = $1`, first)
	if got := found("zqxcomment"); len(got) != 0 {
		t.Errorf("after the rewrite the comment word is still found: %v", got)
	}
	if got := found("zqxvisible"); !same(got, "eins") {
		t.Errorf("after the rewrite the visible word finds %v; want [eins]", got)
	}
	check("after a rewrite")

	exec(`DELETE FROM pages WHERE id = $1`, second)
	if got := found("zqxother"); len(got) != 0 {
		t.Errorf("a deleted page is still found: %v", got)
	}
	check("after a delete")

	rollBackTo(t, ctx, provider, 70)
	if got := columns(); got != 0 {
		t.Errorf("%d of the new columns remain after Down", got)
	}
	if got := triggers(); got != 3 {
		t.Errorf("%d of the three index triggers exist after Down", got)
	}
	// The 00045 index over the source is back.
	if got := found("zqxcomment"); !same(got, "eins") {
		t.Errorf("after Down the source index finds %v for the comment word; want [eins]", got)
	}
	check("after Down")

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	if got := triggers(); got != 3 {
		t.Errorf("%d of the three index triggers exist after the second Up", got)
	}
	if got := found("zqxcomment"); !same(got, "eins") {
		t.Errorf("after the second Up the transitional search finds %v; want [eins]", got)
	}
	check("after the second Up")
}

// TestMigration00074DownAndUp invents nothing for the orders written before the
// stock columns: whether they took pieces is not recorded anywhere, so none
// holds any and none may expire.
func TestMigration00074DownAndUp(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "t.sqlite"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer database.Close()
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	provider, err := migrationProvider(database.Write)
	if err != nil {
		t.Fatalf("migrationProvider: %v", err)
	}
	rollBackTo(t, ctx, provider, 73)

	exec := func(query string, args ...any) int64 {
		t.Helper()
		res, err := database.Write.ExecContext(ctx, query, args...)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	columns := func() int {
		t.Helper()
		var n int
		if err := database.Read.QueryRowContext(ctx,
			`SELECT (SELECT COUNT(*) FROM pragma_table_info('orders') WHERE name IN ('stock_held', 'expired_at', 'stock_recorded'))
			      + (SELECT COUNT(*) FROM pragma_table_info('order_items') WHERE name = 'stock_taken')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	site := exec(`INSERT INTO websites (name, description) VALUES ('A', '')`)
	tracked := exec(`INSERT INTO products (website_id, slug, title, stock, created_at, updated_at)
		VALUES ($1, 'hocker', 'Hocker', 3, '2026-01-01', '2026-01-01')`, site)
	untracked := exec(`INSERT INTO products (website_id, slug, title, created_at, updated_at)
		VALUES ($1, 'tisch', 'Tisch', '2026-01-01', '2026-01-01')`, site)
	order := func(number, status string) int64 {
		return exec(`INSERT INTO orders (website_id, number, token, audience, email, name,
			street, postal_code, city, items_net, items_tax, items_gross,
			total_net, total_tax, total_gross, status, created_at, updated_at)
			VALUES ($1, $2, $2, 'private', 'a@example.ch', 'Anna',
			'x', 'x', 'x', 0, 0, 0, 0, 0, 0, $3, '2026-01-01', '2026-01-01')`, site, number, status)
	}
	item := func(orderID, productID int64, quantity int) int64 {
		return exec(`INSERT INTO order_items (order_id, product_id, title, quantity, tax_bp,
			unit_gross, unit_net, line_net, line_tax, line_gross)
			VALUES ($1, $2, 'x', $3, 810, 4900, 4533, 4533, 367, 4900)`, orderID, productID, quantity)
	}
	open := order("2026-0001", "new")
	taken := item(open, tracked, 2)
	free := item(open, untracked, 3)
	cancelled := order("2026-0002", "cancelled")
	gone := item(cancelled, tracked, 1)

	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	if got := columns(); got != 4 {
		t.Fatalf("%d of 4 columns after Up", got)
	}
	number := func(query string, id int64) int {
		t.Helper()
		var n int
		if err := database.Read.QueryRowContext(ctx, query, id).Scan(&n); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		return n
	}
	const held = `SELECT stock_held FROM orders WHERE id = $1`
	const took = `SELECT stock_taken FROM order_items WHERE id = $1`
	for _, c := range []struct {
		name, query string
		id          int64
		want        int
	}{
		{"open order holds", held, open, 0},
		{"open order is recorded", `SELECT stock_recorded FROM orders WHERE id = $1`, open, 0},
		{"tracked line", took, taken, 0},
		{"untracked line", took, free, 0},
		{"cancelled order holds", held, cancelled, 0},
		{"cancelled line", took, gone, 0},
	} {
		if got := number(c.query, c.id); got != c.want {
			t.Errorf("%s = %d, want %d", c.name, got, c.want)
		}
	}

	rollBackTo(t, ctx, provider, 73)
	if got := columns(); got != 0 {
		t.Errorf("%d of the new columns remain after Down", got)
	}
	if err := RunMigrations(database.Write); err != nil {
		t.Fatalf("RunMigrations after the trip back up: %v", err)
	}
	if got := columns(); got != 4 {
		t.Errorf("%d of 4 columns after the second Up", got)
	}
}
