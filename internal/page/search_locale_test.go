// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package page

import (
	"context"
	"testing"
)

// A visitor's search keeps to the language being served; the admin list and the
// AI tool keep searching every language. The empty language is the main one, as
// in GetPublishedPageIn, and is not "all".
func TestSearchPagesInKeepsToOneLanguage(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()

	de := seed(t, s, ws, "Hofladen", "hofladen", "Zyklopenwolle vom Hof.", "published")
	fr := seed(t, s, ws, "Boutique", "boutique", "Zyklopenwolle de la ferme.", "published")
	if err := s.SetTranslation(ctx, ws, fr.ID, "fr", de.ID); err != nil {
		t.Fatalf("SetTranslation: %v", err)
	}

	slugs := func(rs []SearchResult) string {
		out := ""
		for _, r := range rs {
			out += r.Page.Slug + ","
		}
		return out
	}

	inFr, err := s.SearchPagesIn(ctx, ws, "fr", "Zyklopenwolle", false, 20)
	if err != nil {
		t.Fatalf("SearchPagesIn fr: %v", err)
	}
	if got := slugs(inFr); got != "boutique," {
		t.Errorf("fr search = %q, want only boutique", got)
	}

	inMain, err := s.SearchPagesIn(ctx, ws, "", "Zyklopenwolle", false, 20)
	if err != nil {
		t.Fatalf("SearchPagesIn main: %v", err)
	}
	if got := slugs(inMain); got != "hofladen," {
		t.Errorf("main-language search = %q, want only hofladen", got)
	}

	all, err := s.SearchPages(ctx, ws, "Zyklopenwolle", false, 20)
	if err != nil {
		t.Fatalf("SearchPages: %v", err)
	}
	if len(all) != 2 {
		t.Errorf("SearchPages found %d pages, want both languages (admin and AI keep every language)", len(all))
	}
}
