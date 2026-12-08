// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/db/dbtest"
	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/media"
	"github.com/holzcloud/holzcloud-cms/internal/menu"
	"github.com/holzcloud/holzcloud-cms/internal/page"
	"github.com/holzcloud/holzcloud-cms/internal/snippet"
	tmpl "github.com/holzcloud/holzcloud-cms/internal/template"
)

// newThemeHandler is newTestHandler over a theme of the caller's choosing.
func newThemeHandler(t *testing.T, theme fs.FS) (*Handler, *db.DB) {
	t.Helper()
	dir := t.TempDir()
	database := dbtest.OpenAt(t, filepath.Join(dir, "test.sqlite"))
	loader := tmpl.NewLoader(dir, theme, nil, nil)
	h := NewHandler(page.NewStore(database), menu.NewStore(database), media.NewStore(database), snippet.NewStore(database), loader, nil, dir, theme, false)
	return h, database
}

// homeOnPort8080 asks for the home page on a port the canonical address of a
// website does not carry.
func homeOnPort8080(t *testing.T, h *Handler, ws *domain.Website) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Host = "demo.test:8080"
	req = req.WithContext(domain.WebsiteToContext(req.Context(), ws))
	rec := httptest.NewRecorder()
	if err := h.HandleHome(rec, req); err != nil {
		t.Fatalf("HandleHome: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; want 200", rec.Code)
	}
	return rec.Body.String()
}

func TestThePageImageIsSameOriginAndOGImageStaysAbsolute(t *testing.T) {
	theme := testFS()
	theme["home.html"] = &fstest.MapFile{Data: []byte(
		`{{define "content"}}img=[{{.Page.ImageURL}}] og=[{{.Meta.OGImage}}]{{end}}`)}
	h, database := newThemeHandler(t, theme)

	ws := seedWebsite(t, database, "Hof")
	m := seedMedia(t, database, ws.ID, "hof.jpg", "image/jpeg")
	seedImagePage(t, database, ws.ID, "home", "published", "", "<p>x</p>", &m.ID)

	body := homeOnPort8080(t, h, ws)
	path := fmt.Sprintf("/media/%d/hof.jpg", ws.ID)
	if want := "img=[" + path + "]"; !strings.Contains(body, want) {
		t.Errorf("want %s in:\n%s", want, body)
	}
	_, og, _ := strings.Cut(body, "og=[")
	og, _, _ = strings.Cut(og, "]")
	if !strings.HasPrefix(og, "http") || !strings.HasSuffix(og, path) {
		t.Errorf("OGImage = %q; want an absolute URL ending in %s", og, path)
	}

	// A page pointing at another website's picture shows none.
	other := seedWebsite(t, database, "Andere")
	seedImagePage(t, database, other.ID, "home", "published", "", "<p>x</p>", &m.ID)
	body = homeOnPort8080(t, h, other)
	if !strings.Contains(body, "img=[] og=[]") {
		t.Errorf("another website's picture reached the page:\n%s", body)
	}
}

// The shipped weide theme, end to end: the hero image is on this origin and
// og:image keeps the absolute address.
func TestTheWeideHeroLoadsOnAPortTheCanonicalAddressLacks(t *testing.T) {
	h, database := newThemeHandler(t, os.DirFS("../../cmd/holzcloud/templates/public/weide"))
	ws := seedWebsite(t, database, "Hof")
	m := seedMedia(t, database, ws.ID, "hof.jpg", "image/jpeg")
	seedImagePage(t, database, ws.ID, "home", "published", "", "<p>x</p>", &m.ID)

	body := homeOnPort8080(t, h, ws)
	if want := fmt.Sprintf(`class="site-art__bild" src="/media/%d/hof.jpg"`, ws.ID); !strings.Contains(body, want) {
		t.Errorf("want %s in:\n%s", want, body)
	}
	if !strings.Contains(body, `property="og:image" content="http`) {
		t.Errorf("og:image is not absolute:\n%s", body)
	}
	if strings.Contains(body, `src="http`) {
		t.Errorf("the page loads a subresource by an absolute address:\n%s", body)
	}
}
