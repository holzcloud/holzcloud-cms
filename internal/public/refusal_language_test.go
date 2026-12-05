// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/i18n"
	"github.com/holzcloud/holzcloud-cms/internal/plugin"
)

// A submission refused as a whole is answered in one sentence in the language
// of the page, with its status, and with Retry-After where the refusal comes
// back later. The German and French literals
// are spelled out so the test proves the catalogue holds them, not only that
// the function agrees with itself.
func TestAWholeRefusalAnswersInThePagesLanguage(t *testing.T) {
	cases := []struct {
		lang   string
		status int
		retry  time.Duration
		header string
		want   string
	}{
		{"de", http.StatusServiceUnavailable, 10 * time.Second, "10", "Gerade werden viele Dateien gesendet. Bitte versuche es gleich noch einmal."},
		{"fr", http.StatusServiceUnavailable, 10 * time.Second, "10", "Beaucoup de fichiers sont envoyés en ce moment. Réessaie dans un instant."},
		{"de", http.StatusTooManyRequests, 90 * time.Second, "90", "Aus deinem Netz werden zu viele Dateien gesendet. Bitte versuche es später noch einmal."},
		{"fr", http.StatusTooManyRequests, 90 * time.Second, "90", "Trop de fichiers sont envoyés depuis ton réseau. Réessaie plus tard."},
		{"de", http.StatusRequestEntityTooLarge, 0, "", "Das Formular ist mit seinen Dateien zu groß."},
		{"fr", http.StatusRequestEntityTooLarge, 0, "", "Le formulaire et ses fichiers sont trop volumineux."},
		{"de", http.StatusBadRequest, 0, "", "Das Formular war nicht lesbar."},
		{"fr", http.StatusBadRequest, 0, "", "Le formulaire n'était pas lisible."},
	}
	for _, c := range cases {
		t.Run(c.lang+"/"+http.StatusText(c.status), func(t *testing.T) {
			if got := refusalSentence(c.lang, c.status); got != c.want {
				t.Errorf("refusalSentence(%q, %d) = %q, want %q", c.lang, c.status, got, c.want)
			}
			req := httptest.NewRequest("POST", "/echo", nil)
			req = req.WithContext(i18n.WithLang(req.Context(), c.lang))
			rec := httptest.NewRecorder()
			writeRefusal(rec, req, &uploadRefusal{Status: c.status, RetryAfter: c.retry})

			if rec.Code != c.status {
				t.Errorf("status %d, want %d", rec.Code, c.status)
			}
			if got := rec.Header().Get("Retry-After"); got != c.header {
				t.Errorf("Retry-After %q, want %q", got, c.header)
			}
			if got := rec.Body.String(); got != c.want+"\n" {
				t.Errorf("body %q, want %q", got, c.want+"\n")
			}
			if got := rec.Body.String(); got == http.StatusText(c.status)+"\n" {
				t.Errorf("the visitor still reads the status text %q", got)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Errorf("Content-Type %q, want text/plain", ct)
			}
		})
	}
}

// Through the real chain: LocaleMiddleware puts the page's language into the
// context, PluginMiddleware answers the refusal in it.
func TestAFullServerAnswersInThePagesLanguageThroughTheMiddleware(t *testing.T) {
	cases := []struct{ lang, want string }{
		{"de", "Gerade werden viele Dateien gesendet. Bitte versuche es gleich noch einmal."},
		{"fr", "Beaucoup de fichiers sont envoyés en ce moment. Réessaie dans un instant."},
	}
	for _, c := range cases {
		t.Run(c.lang, func(t *testing.T) {
			h, ws, _ := echoAttachRoute(t, plugin.Limits{CallTimeout: 500 * time.Millisecond})
			leaves := fillTheServer(t, h.uploads)
			t.Cleanup(func() {
				for _, leave := range leaves {
					leave()
				}
			})
			site := *ws
			site.Locale = c.lang

			body, ctype := rawMultipart(t, false, fld("name", "Anna"), filePart("anhang", "bild.png", bigPNG(64<<10)))
			req := httptest.NewRequest("POST", "http://velowerkstatt.test/echo", bytes.NewReader(body))
			req.Header.Set("Content-Type", ctype)
			req = req.WithContext(domain.WebsiteToContext(req.Context(), &site))
			rec := httptest.NewRecorder()
			LocaleMiddleware(h.PluginMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				t.Error("a refused submission went past the middleware")
			}))).ServeHTTP(rec, req)

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("status %d, want 503", rec.Code)
			}
			if n := retryAfter(t, rec); n < 1 {
				t.Errorf("Retry-After %d, want at least 1", n)
			}
			if got := rec.Body.String(); got != c.want+"\n" {
				t.Errorf("body %q, want %q", got, c.want+"\n")
			}
		})
	}
}
