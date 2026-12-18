// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package menu

import (
	"context"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/db/dbtest"
)

func TestUpdateItemFullChangesEveryField(t *testing.T) {
	database := dbtest.Open(t)
	ctx := context.Background()
	if _, err := database.Write.ExecContext(ctx, `INSERT INTO websites (name) VALUES ('W')`); err != nil {
		t.Skipf("cannot seed a website: %v", err)
	}
	s := NewStore(database)
	m, err := s.CreateMenu(ctx, 1, "M", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := s.CreateItem(ctx, m.ID, nil, "A", "custom", "", nil, 0)
	b, _ := s.CreateItem(ctx, m.ID, nil, "B", "custom", "", nil, 1)
	if err := s.UpdateItemFull(ctx, b.ID, &a.ID, "B2", "url", "https://x.org/", nil, 4); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetItem(ctx, b.ID)
	if got.Title != "B2" || got.ItemType != "url" || got.URL != "https://x.org/" || got.SortOrder != 4 ||
		got.ParentID == nil || *got.ParentID != a.ID {
		t.Errorf("stored %+v", got)
	}
}

// The schema cannot say that a menu item's page belongs to the menu's website,
// so a row can point across. Every read has to answer such a row as "no page",
// exactly like a draft, rather than show the other website's slug.
func TestAMenuItemNeverResolvesToAnotherWebsitesPage(t *testing.T) {
	database := dbtest.Open(t)
	ctx := context.Background()
	for _, name := range []string{"A", "B"} {
		if _, err := database.Write.ExecContext(ctx, `INSERT INTO websites (name) VALUES ($1)`, name); err != nil {
			t.Fatalf("seed website %s: %v", name, err)
		}
	}
	seedPage := func(websiteID int64, slug string) int64 {
		t.Helper()
		res, err := database.Write.ExecContext(ctx,
			`INSERT INTO pages (website_id, title, slug, locale, status, content_markdown, content_html)
			 VALUES ($1, $2, $2, '', 'published', 'x', '<p>x</p>')`, websiteID, slug)
		if err != nil {
			t.Fatalf("seed page %s: %v", slug, err)
		}
		id, _ := res.LastInsertId()
		return id
	}
	ownPage := seedPage(1, "eigene-seite")
	foreignPage := seedPage(2, "fremde-seite")

	s := NewStore(database)
	m, err := s.CreateMenu(ctx, 1, "M", "main", "")
	if err != nil {
		t.Fatal(err)
	}
	own, err := s.CreateItem(ctx, m.ID, nil, "Eigene", "page", "", &ownPage, 0)
	if err != nil {
		t.Fatal(err)
	}
	// CreateItem does not check the website; that is the hole.
	foreign, err := s.CreateItem(ctx, m.ID, nil, "Fremde", "page", "", &foreignPage, 1)
	if err != nil {
		t.Fatal(err)
	}

	slugs := func(read string, get func(id int64) string) {
		t.Helper()
		if got := get(own.ID); got != "eigene-seite" {
			t.Errorf("%s: own item has slug %q, want eigene-seite", read, got)
		}
		if got := get(foreign.ID); got != "" {
			t.Errorf("%s: an item pointing at another website's page has slug %q, want none", read, got)
		}
	}

	slugs("GetItem", func(id int64) string {
		it, err := s.GetItem(ctx, id)
		if err != nil || it == nil {
			t.Fatalf("GetItem %d: %v", id, err)
		}
		return it.PageSlug
	})

	items, err := s.ListItems(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	slugs("ListItems", func(id int64) string {
		for _, it := range items {
			if it.ID == id {
				return it.PageSlug
			}
		}
		t.Fatalf("ListItems: item %d missing", id)
		return ""
	})

	tree, err := s.GetMenuTreeIn(ctx, 1, "main", "")
	if err != nil {
		t.Fatal(err)
	}
	slugs("GetMenuTreeIn", func(id int64) string {
		for _, n := range tree {
			if n.ID == id {
				return n.PageSlug
			}
		}
		t.Fatalf("GetMenuTreeIn: item %d missing", id)
		return ""
	})
}
