// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"net/http"
	"strings"
	"testing"
)

// The core search does what the plugin search does, for the same reason: on a
// second language it lists that language's pages and links them under its
// prefix, so a French visitor is not thrown back into the main language.
func TestHandleSearchLinksIntoTheLanguageBeingServed(t *testing.T) {
	h, database := newTestHandler(t)
	ws := multilingualSite(t, database, "fr")
	de := seedPageIn(t, database, ws.ID, "Hofladen", "hofladen", "Zyklopenwolle vom Hof.", "published", "", 0)
	seedPageIn(t, database, ws.ID, "Boutique", "boutique", "Zyklopenwolle de la ferme.", "published", "fr", de.ID)

	fr := throughMiddleware(h.HandleSearch, ws, "/fr/suche?q=Zyklopenwolle", "")
	if fr.Code != http.StatusOK {
		t.Fatalf("/fr/suche: status %d, body: %s", fr.Code, fr.Body.String())
	}
	if body := fr.Body.String(); !strings.Contains(body, `href="/fr/boutique"`) ||
		strings.Contains(body, "hofladen") || strings.Contains(body, `href="/boutique"`) {
		t.Errorf("/fr/suche must list only the French page, linked as /fr/boutique:\n%s", body)
	}

	main := throughMiddleware(h.HandleSearch, ws, "/suche?q=Zyklopenwolle", "")
	if main.Code != http.StatusOK {
		t.Fatalf("/suche: status %d, body: %s", main.Code, main.Body.String())
	}
	if body := main.Body.String(); !strings.Contains(body, `href="/hofladen"`) || strings.Contains(body, "boutique") {
		t.Errorf("/suche must list only the German page, linked as /hofladen:\n%s", body)
	}
}
