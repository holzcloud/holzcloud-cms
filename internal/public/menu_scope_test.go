// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/menu"
)

// A menu item whose page belongs to another website must not become a link on
// the public page: the title stays as plain text and the other website's slug
// appears nowhere in the HTML.
func TestAForeignMenuItemIsNoLinkOnThePage(t *testing.T) {
	h, database := newTestHandler(t)
	a := seedWebsite(t, database, "Site A")
	b := seedWebsite(t, database, "Site B")
	seedPage(t, database, a.ID, "Startseite", "home", "x", "published")
	seedPage(t, database, a.ID, "Eigene", "eigene-seite", "x", "published")
	seedPage(t, database, b.ID, "Fremde", "fremde-seite", "x", "published")

	var ownID, foreignID int64
	if err := database.Read.QueryRow(`SELECT id FROM pages WHERE website_id = $1 AND slug = 'eigene-seite'`, a.ID).Scan(&ownID); err != nil {
		t.Fatal(err)
	}
	if err := database.Read.QueryRow(`SELECT id FROM pages WHERE website_id = $1 AND slug = 'fremde-seite'`, b.ID).Scan(&foreignID); err != nil {
		t.Fatal(err)
	}

	menus := menu.NewStore(database)
	m, err := menus.CreateMenu(context.Background(), a.ID, "Haupt", "main", "")
	if err != nil {
		t.Fatalf("CreateMenu: %v", err)
	}
	if _, err := menus.CreateItem(context.Background(), m.ID, nil, "EigeneSeite", "page", "", &ownID, 0); err != nil {
		t.Fatalf("CreateItem own: %v", err)
	}
	// CreateItem does not check the website, which is how such a row exists.
	if _, err := menus.CreateItem(context.Background(), m.ID, nil, "FremdeSeite", "page", "", &foreignID, 1); err != nil {
		t.Fatalf("CreateItem foreign: %v", err)
	}

	rec, err := request(h.HandleHome, a, "GET", "/")
	if err != nil {
		t.Fatalf("HandleHome: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()

	if !strings.Contains(body, `href="/eigene-seite"`) {
		t.Errorf("the item of its own website is not a link:\n%s", body)
	}
	if !strings.Contains(body, "FremdeSeite") {
		t.Errorf("the foreign item's title is gone; it should stay as plain text:\n%s", body)
	}
	if strings.Contains(body, "fremde-seite") {
		t.Errorf("the page carries the other website's slug:\n%s", body)
	}
}
