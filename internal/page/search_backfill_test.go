// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package page

import (
	"context"
	"fmt"
	"testing"
)

// putBackAsMigrationLeavesIt makes every page look as migration 00071 leaves
// it: the source in search_text, nothing rewritten yet.
func putBackAsMigrationLeavesIt(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.DB.Write.Exec(`UPDATE pages SET search_text = content_markdown, search_rev = 0`); err != nil {
		t.Fatal(err)
	}
}

func countFound(t *testing.T, s *Store, ws int64, q string) int {
	t.Helper()
	r, err := s.SearchPages(context.Background(), ws, q, false, 50)
	if err != nil {
		t.Fatalf("SearchPages(%q): %v", q, err)
	}
	return len(r)
}

func seedWithComment(t *testing.T, s *Store, ws int64, n int) {
	t.Helper()
	md := fmt.Sprintf("Sichtbar zqxvisible%d\n\n<!-- zqxcomment%d -->\n", n, n)
	html, err := RenderMarkdown(md)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreatePage(context.Background(), PageCreate{
		WebsiteID: ws, Title: fmt.Sprintf("Seite %d", n), Slug: fmt.Sprintf("seite-%d", n),
		Markdown: md, HTML: html, Status: "published",
	}); err != nil {
		t.Fatalf("CreatePage: %v", err)
	}
}

func integrityCheck(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.DB.Write.Exec(`INSERT INTO pages_fts(pages_fts, rank) VALUES('integrity-check', 1)`); err != nil {
		t.Fatalf("pages_fts integrity-check: %v", err)
	}
}

func TestBackfillRewritesPagesSavedBeforeTheUpgrade(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	for i := 1; i <= 5; i++ {
		seedWithComment(t, s, ws, i)
	}
	putBackAsMigrationLeavesIt(t, s)

	if countFound(t, s, ws, "zqxcomment3") != 1 {
		t.Fatal("transitional search should still find a page by its source")
	}

	n, err := s.BackfillSearch(ctx, 2)
	if err != nil {
		t.Fatalf("BackfillSearch: %v", err)
	}
	if n != 5 {
		t.Errorf("BackfillSearch rewrote %d pages; want 5", n)
	}
	if countFound(t, s, ws, "zqxcomment3") != 0 {
		t.Error("the comment is still found after the backfill")
	}
	if countFound(t, s, ws, "zqxvisible3") != 1 {
		t.Error("the visible word is not found after the backfill")
	}
	var behind int
	if err := s.DB.Read.QueryRow(`SELECT count(*) FROM pages WHERE search_rev <> $1`, SearchRev).Scan(&behind); err != nil {
		t.Fatal(err)
	}
	if behind != 0 {
		t.Errorf("%d pages are not at search_rev %d", behind, SearchRev)
	}
	integrityCheck(t, s)

	n, err = s.BackfillSearch(ctx, 2)
	if err != nil || n != 0 {
		t.Errorf("second BackfillSearch = %d, %v; want 0, nil", n, err)
	}
}

// A batch is read, an editor saves one of its pages, then the batch is
// written: the editor's text stays.
func TestBackfillLeavesANewerSaveAlone(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	seedWithComment(t, s, ws, 1)
	seedWithComment(t, s, ws, 2)
	putBackAsMigrationLeavesIt(t, s)

	rows, err := s.readSearchBatch(ctx, 10)
	if err != nil || len(rows) != 2 {
		t.Fatalf("readSearchBatch = %d rows, %v; want 2", len(rows), err)
	}

	md := "Neu zqxeditor"
	html, _ := RenderMarkdown(md)
	if err := s.UpdatePage(ctx, rows[0].id, PageUpdate{
		Title: "Seite 1", Slug: "seite-1", Markdown: md, HTML: html, Status: "published",
	}); err != nil {
		t.Fatalf("UpdatePage: %v", err)
	}

	n, err := s.writeSearchBatch(ctx, rows)
	if err != nil {
		t.Fatalf("writeSearchBatch: %v", err)
	}
	if n != 1 {
		t.Errorf("writeSearchBatch changed %d rows; want only the one nobody had saved", n)
	}
	if countFound(t, s, ws, "zqxeditor") != 1 {
		t.Error("the editor's new text is not found: the backfill overwrote the save")
	}
	if countFound(t, s, ws, "zqxvisible1") != 0 {
		t.Error("the old text of the saved page is found again")
	}
	if countFound(t, s, ws, "zqxvisible2") != 1 {
		t.Error("the other page was not rewritten")
	}
	integrityCheck(t, s)
}

func TestBackfillStopsWhenAskedTo(t *testing.T) {
	s, ws := newTestStore(t)
	for i := 1; i <= 4; i++ {
		seedWithComment(t, s, ws, i)
	}
	putBackAsMigrationLeavesIt(t, s)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	n, err := s.BackfillSearch(ctx, 2)
	if err == nil {
		t.Fatal("BackfillSearch with a cancelled context returned no error")
	}
	if n >= 4 {
		t.Errorf("BackfillSearch wrote %d pages after it was asked to stop", n)
	}
	if countFound(t, s, ws, "zqxcomment1") != 1 {
		t.Error("a page was rewritten although the context was cancelled")
	}
}
