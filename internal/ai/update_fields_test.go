// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"context"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/field"
	"github.com/holzcloud/holzcloud-cms/internal/page"
)

// A page of a website's own kind carries fields that belong to that kind.
// Saving it through update_page must judge them by the kind, as the admin side
// does. Judged by "page" they have no definition and are thrown away.
func TestUpdatingAPageOfAnOwnKindKeepsItsFields(t *testing.T) {
	database := newTestDB(t)
	ts, fields, wsID, key := serveWithFields(t, database)
	ctx := context.Background()

	if _, err := fields.Create(ctx, field.Def{
		WebsiteID: wsID, Key: "lead", Label: "Lead", Kind: field.KindText, AppliesTo: "modul",
	}); err != nil {
		t.Fatalf("lead: %v", err)
	}
	for _, key := range []string{"cards", "notes"} {
		group, err := fields.Create(ctx, field.Def{
			WebsiteID: wsID, Key: key, Label: key, Kind: field.KindGroup, AppliesTo: "modul",
		})
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		if _, err := fields.Create(ctx, field.Def{
			WebsiteID: wsID, ParentID: group.ID, Key: "title", Label: "Title", Kind: field.KindText,
		}); err != nil {
			t.Fatalf("%s title: %v", key, err)
		}
	}

	stored, err := field.Encode(field.Data{
		Values: field.Values{"lead": "The lead"},
		Rows:   map[string][]field.Values{"cards": {{"title": "First card"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	pages := page.NewStore(database)
	p, err := pages.CreatePage(ctx, page.PageCreate{
		WebsiteID: wsID, Title: "Module", Slug: "module-one", Status: "draft",
		Kind: page.KindPage, TypeKey: "modul", Fields: stored,
	})
	if err != nil {
		t.Fatal(err)
	}

	answer, failed := callTool(t, ts, key, "update_page", map[string]any{
		"id":     p.ID,
		"groups": map[string]any{"notes": []map[string]any{{"title": "A note"}}},
	})
	if failed {
		t.Fatalf("update_page: %v", answer["text"])
	}

	after, err := pages.GetPage(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	data := field.Decode(after.Fields)
	if got := data.Values["lead"]; got != "The lead" {
		t.Errorf("lead = %q, want it kept", got)
	}
	if rows := data.Row("cards"); len(rows) != 1 || rows[0]["title"] != "First card" {
		t.Errorf("cards = %v, want them kept", rows)
	}
	if rows := data.Row("notes"); len(rows) != 1 || rows[0]["title"] != "A note" {
		t.Errorf("notes = %v, want the given row", rows)
	}
}
