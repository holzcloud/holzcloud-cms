// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/block"
	"github.com/holzcloud/holzcloud-cms/internal/page"
)

// A restore brings back what a revision holds — title, text, blocks — and
// nothing it does not hold is lost on the way. It used to send an update with
// the excerpt, the schedule and the fields left empty, which cleared them, and
// it rendered a block page's plain text, which turned its blocks into prose.
func TestRevisionRestoreKeepsSettingsAndBlocks(t *testing.T) {
	h, sm, database, ws := newTestAdmin(t)
	ctx := context.Background()
	store := page.NewStore(database)
	p := seedPage(t, database, ws.ID, "Titel", "titel", "", "draft")

	// A block page with an excerpt and a meta description of its own.
	built, err := h.OpSetPageBlocks(ctx, ws.ID, p.ID, 0, []block.Block{
		{Type: block.TypeQuote, Text: "Gutes Holz", Source: "Oma"},
	})
	if err != nil {
		t.Fatalf("OpSetPageBlocks: %v", err)
	}
	if !strings.Contains(built.ContentHTML, "hc-zitat") {
		t.Fatalf("the blocks were not rendered: %q", built.ContentHTML)
	}
	withMeta, err := h.OpEditPage(ctx, ws.ID, p.ID, 0, func(_ *page.Page, u *page.PageUpdate) error {
		u.Meta.Excerpt, u.Meta.MetaDescription = "Kurz", "Für Suchmaschinen"
		return nil
	})
	if err != nil {
		t.Fatalf("OpEditPage: %v", err)
	}

	// Then written over as plain text.
	if err := store.UpdatePage(ctx, p.ID, page.PageUpdate{
		Title: "Titel", Slug: "titel", Markdown: "neu", HTML: "<p>neu</p>", Status: "draft",
		Meta:            page.PageMeta{Excerpt: "Kurz", MetaDescription: "Für Suchmaschinen"},
		ExpectedVersion: withMeta.Version,
	}); err != nil {
		t.Fatalf("UpdatePage: %v", err)
	}
	revs, err := store.ListRevisions(ctx, p.ID)
	if err != nil || len(revs) == 0 || revs[0].Blocks == "" {
		t.Fatalf("no block revision: %v %+v", err, revs)
	}

	// Through the screen, which shares restoreRevision with the tools.
	serve(t, h, sm, h.HandlePageRevisionRestore, postForm("/restore", nil, map[string]string{
		"id": strconv.FormatInt(ws.ID, 10), "pageID": strconv.FormatInt(p.ID, 10),
		"revID": strconv.FormatInt(revs[0].ID, 10),
	}))

	after, _ := store.GetPage(ctx, p.ID)
	if after.Blocks == "" || !strings.Contains(after.ContentHTML, "hc-zitat") {
		t.Errorf("the blocks did not come back: blocks %q, html %q", after.Blocks, after.ContentHTML)
	}
	if after.Excerpt != "Kurz" || after.MetaDescription != "Für Suchmaschinen" {
		t.Errorf("the restore cleared the settings: %q / %q", after.Excerpt, after.MetaDescription)
	}
}

// A copy of a block page is a block page, and a copy is always a draft.
func TestDuplicateCopiesTheBlocks(t *testing.T) {
	h, _, database, ws := newTestAdmin(t)
	ctx := context.Background()
	p := seedPage(t, database, ws.ID, "Start", "start", "", "published")
	if _, err := h.OpSetPageBlocks(ctx, ws.ID, p.ID, 0, []block.Block{{Type: block.TypeDivider}}); err != nil {
		t.Fatal(err)
	}

	cp, err := h.OpDuplicatePage(ctx, ws.ID, p.ID)
	if err != nil {
		t.Fatalf("OpDuplicatePage: %v", err)
	}
	if cp.Blocks == "" || cp.Status != "draft" || cp.Slug == "start" {
		t.Errorf("copy: blocks %q, status %q, slug %q", cp.Blocks, cp.Status, cp.Slug)
	}
}

// Every Op checks that the page belongs to the website it was named with: the
// ids come from outside.
func TestPageOpsStayWithTheirWebsite(t *testing.T) {
	h, _, database, ws := newTestAdmin(t)
	ctx := context.Background()
	other, err := h.domains.CreateWebsite(ctx, "Andere", "")
	if err != nil {
		t.Fatal(err)
	}
	p := seedPage(t, database, ws.ID, "Meins", "meins", "text", "draft")

	if _, err := h.OpTrashPage(ctx, other.ID, p.ID); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("OpTrashPage across websites: %v", err)
	}
	if _, err := h.OpSetPageBlocks(ctx, other.ID, p.ID, 0, []block.Block{{Type: block.TypeDivider}}); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("OpSetPageBlocks across websites: %v", err)
	}
	if _, err := h.OpDuplicatePage(ctx, other.ID, p.ID); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("OpDuplicatePage across websites: %v", err)
	}
	if _, _, err := h.OpShareLink(ctx, other.ID, p.ID, 1); !errors.Is(err, page.ErrNotFound) {
		t.Errorf("OpShareLink across websites: %v", err)
	}
}

// A revision holds the website's own fields, and a restore brings them back —
// including the state in which there were none.
func TestRevisionRestoreBringsTheFieldsBack(t *testing.T) {
	h, _, database, ws := newTestAdmin(t)
	ctx := context.Background()
	store := page.NewStore(database)
	const old, current = `{"werte":{"lead":"alt"}}`, `{"werte":{"lead":"neu"}}`

	for _, before := range []string{old, ""} {
		p := seedPage(t, database, ws.ID, "Titel", "titel", "text", "draft")
		if err := store.SetFields(ctx, p.ID, before); err != nil {
			t.Fatal(err)
		}
		if _, err := h.OpEditPage(ctx, ws.ID, p.ID, 0, func(_ *page.Page, u *page.PageUpdate) error {
			u.Fields = current
			return nil
		}); err != nil {
			t.Fatalf("OpEditPage: %v", err)
		}
		revs, err := store.ListRevisions(ctx, p.ID)
		if err != nil || len(revs) != 1 {
			t.Fatalf("ListRevisions after a fields-only save: %v (%d)", err, len(revs))
		}
		after, _, err := h.OpRestoreRevision(ctx, ws.ID, p.ID, revs[0].ID)
		if err != nil {
			t.Fatalf("OpRestoreRevision: %v", err)
		}
		if after.Fields != before {
			t.Errorf("fields = %q after restore, want %q", after.Fields, before)
		}
	}
}

// A revision from before fields were recorded says nothing about them, so
// restoring it moves title and text and leaves the current fields alone.
func TestRestoringARevisionWithoutFieldsKeepsTheCurrentOnes(t *testing.T) {
	h, _, database, ws := newTestAdmin(t)
	ctx := context.Background()
	store := page.NewStore(database)
	const current = `{"werte":{"lead":"neu"}}`
	p := seedPage(t, database, ws.ID, "Titel", "titel", "text", "draft")
	if err := store.SetFields(ctx, p.ID, current); err != nil {
		t.Fatal(err)
	}
	// Written the way every revision was written before the column existed.
	res, err := database.Write.Exec(`INSERT INTO page_revisions (page_id, title, slug, content_markdown, status)
		VALUES ($1, 'Alter Titel', 'titel', 'alter text', 'draft')`, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	revID, _ := res.LastInsertId()

	after, _, err := h.OpRestoreRevision(ctx, ws.ID, p.ID, revID)
	if err != nil {
		t.Fatalf("OpRestoreRevision: %v", err)
	}
	if after.Title != "Alter Titel" || after.ContentMarkdown != "alter text" {
		t.Errorf("title/text = %q / %q", after.Title, after.ContentMarkdown)
	}
	if after.Fields != current {
		t.Errorf("fields = %q, want the current ones kept", after.Fields)
	}
}
