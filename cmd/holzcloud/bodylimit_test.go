// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"html"
	"io"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/alexedwards/scs/v2"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// These tests drive the real router with the real CSRF protection, because the
// limit on a request body only matters for what runs behind it in that order.

// uploadRouter is the router with the real CSRF protection and one website.
func uploadRouter(t *testing.T) (http.Handler, *scs.SessionManager, *db.DB) {
	t.Helper()
	return testRouterWith(t, routerTweaks{csrf: true, maxVideoSize: 64 << 20, seed: hostSeed("", true)})
}

// emptySpool points TMPDIR at an empty directory. Call it after the router is
// built.
func emptySpool(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

func assertSpoolEmpty(t *testing.T, dir, what string) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(dir, "multipart-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) > 0 {
		t.Errorf("%s: %d temporary files left behind", what, len(left))
	}
}

// countedBody counts what the server reads of a request body.
type countedBody struct {
	r    io.Reader
	read int64
}

func (c *countedBody) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += int64(n)
	return n, err
}

func (c *countedBody) Close() error { return nil }

// multipartUpload builds a form with the given fields and one file.
func multipartUpload(t *testing.T, fields map[string]string, field, filename string, data []byte) (body []byte, contentType string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for name, value := range fields {
		if err := w.WriteField(name, value); err != nil {
			t.Fatal(err)
		}
	}
	part, err := w.CreateFormFile(field, filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), w.FormDataContentType()
}

// send posts a body. A declared length of -1 is what a chunked request looks
// like.
func send(handler http.Handler, target string, body []byte, contentType string, declared int64, cookies ...*http.Cookie) (*httptest.ResponseRecorder, int64) {
	counted := &countedBody{r: bytes.NewReader(body)}
	req := httptest.NewRequest("POST", target, nil)
	req.Host = "admin.test"
	req.Body = counted
	req.ContentLength = declared
	req.Header.Set("Content-Type", contentType)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec, counted.read
}

func TestAnAnonymousLargeBodyIsRefusedBeforeItIsStored(t *testing.T) {
	handler, _, _ := uploadRouter(t)
	spool := emptySpool(t)
	body, contentType := multipartUpload(t, nil, "media", "big.bin", make([]byte, 40<<20))

	for _, target := range []string{"/admin/login", "/admin/setup", "/admin/websites/new", "/admin/nirgendwo"} {
		for _, declared := range []int64{int64(len(body)), -1} {
			rec, read := send(handler, target, body, contentType, declared)
			if rec.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("%s (length %d): status %d; want 413", target, declared, rec.Code)
			}
			if read > web.MaxFormBytes+1 {
				t.Errorf("%s (length %d): %d bytes read; want at most %d", target, declared, read, web.MaxFormBytes+1)
			}
			assertSpoolEmpty(t, spool, target)
		}
	}
}

// uploadActions reads the addresses of every form with files out of the admin
// templates, so that a new form cannot be forgotten in the table of limits.
func uploadActions(t *testing.T) []string {
	t.Helper()
	form := regexp.MustCompile(`<form [^>]*enctype="multipart/form-data"[^>]*>`)
	action := regexp.MustCompile(`action="([^"]*)"`)
	website := regexp.MustCompile(`\{\{\$?\.WebsiteID\}\}`)

	names, err := fs.Glob(staticFS, "templates/admin/*.html")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, name := range names {
		src, err := fs.ReadFile(staticFS, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, tag := range form.FindAllString(string(src), -1) {
			m := action.FindStringSubmatch(tag)
			if m == nil {
				t.Errorf("%s: a form with files has no action: %s", name, tag)
				continue
			}
			found[website.ReplaceAllString(m[1], "1")] = true
		}
	}
	if len(found) < 8 {
		t.Fatalf("only %d forms with files found; the expression has stopped matching", len(found))
	}
	var out []string
	for a := range found {
		out = append(out, a)
	}
	sort.Strings(out)
	return out
}

// Without a valid session an upload address is held to the ordinary limit, and
// the answer is the sign-in page: an expired session is the usual cause.
func TestAnUploadWithoutAValidSessionGoesToTheSignIn(t *testing.T) {
	handler, sm, database := uploadRouter(t)
	gone := seedUser(t, handler, sm, database, "gone@test", "admin")
	if _, err := database.Write.ExecContext(context.Background(),
		`DELETE FROM users WHERE email = 'gone@test'`); err != nil {
		t.Fatal(err)
	}
	actions := uploadActions(t)
	spool := emptySpool(t)
	body, contentType := multipartUpload(t, nil, "media", "big.bin", make([]byte, 40<<20))

	for _, who := range []struct {
		name    string
		cookies []*http.Cookie
	}{
		{"anonymous", nil},
		{"a deleted account", []*http.Cookie{gone}},
	} {
		for _, target := range actions {
			for _, declared := range []int64{int64(len(body)), -1} {
				rec, read := send(handler, target, body, contentType, declared, who.cookies...)
				if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/login" {
					t.Errorf("%s, %s (length %d): status %d to %q; want 303 to /admin/login",
						who.name, target, declared, rec.Code, rec.Header().Get("Location"))
				}
				if read > web.MaxFormBytes+1 {
					t.Errorf("%s, %s: %d bytes read", who.name, target, read)
				}
				assertSpoolEmpty(t, spool, target)
			}
		}
	}
}

// signedInUpload returns the cookies and the CSRF token of an editor who has
// the media page open.
func signedInUpload(t *testing.T, handler http.Handler, sm *scs.SessionManager, database *db.DB) ([]*http.Cookie, string) {
	t.Helper()
	session := seedUser(t, handler, sm, database, "upload@test", "editor")
	rec := do(handler, "GET", "/admin/websites/1/media", session)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET the media page: %d", rec.Code)
	}
	m := regexp.MustCompile(`name="gorilla\.csrf\.Token" value="([^"]+)"`).FindStringSubmatch(rec.Body.String())
	if m == nil {
		t.Fatal("no CSRF token on the media page")
	}
	cookies := []*http.Cookie{session}
	for _, c := range rec.Result().Cookies() {
		if c.Name != sm.Cookie.Name {
			cookies = append(cookies, c)
		}
	}
	return cookies, html.UnescapeString(m[1])
}

// video is an MP4 of size bytes: the file type box and one media data box.
func video(size int) []byte {
	const header = "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"
	out := make([]byte, size)
	n := copy(out, header)
	binary.BigEndian.PutUint32(out[n:], uint32(size-n))
	copy(out[n+4:], "mdat")
	return out
}

const mediaUploadTarget = "/admin/websites/1/media/upload"

func TestARefusedUploadLeavesNoTemporaryFile(t *testing.T) {
	handler, sm, database := uploadRouter(t)
	cookies, _ := signedInUpload(t, handler, sm, database)
	spool := emptySpool(t)
	body, contentType := multipartUpload(t, nil, "media", "film.mp4", video(33<<20))

	rec, _ := send(handler, mediaUploadTarget, body, contentType, int64(len(body)), cookies...)
	if rec.Code != http.StatusForbidden {
		t.Errorf("an upload without a token: status %d; want 403", rec.Code)
	}
	assertSpoolEmpty(t, spool, "an upload without a token")
}

func TestALargeUploadIsStoredAndCleanedUp(t *testing.T) {
	handler, sm, database := uploadRouter(t)
	cookies, token := signedInUpload(t, handler, sm, database)
	spool := emptySpool(t)
	body, contentType := multipartUpload(t, map[string]string{"gorilla.csrf.Token": token},
		"media", "film.mp4", video(33<<20))

	rec, _ := send(handler, mediaUploadTarget, body, contentType, int64(len(body)), cookies...)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/websites/1/media" {
		t.Errorf("status %d to %q; want 303 to the media page", rec.Code, rec.Header().Get("Location"))
	}
	var stored int
	if err := database.Read.QueryRow(`SELECT COUNT(*) FROM media WHERE website_id = 1`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 1 {
		t.Errorf("%d files stored; want 1", stored)
	}
	assertSpoolEmpty(t, spool, "a stored upload")
}

func TestAnUploadOverTheRoutesLimitGoesBackWithAMessage(t *testing.T) {
	handler, sm, database := uploadRouter(t)
	cookies, token := signedInUpload(t, handler, sm, database)
	spool := emptySpool(t)
	// The route takes max(20 × MaxMediaSize, MaxVideoSize), 64 MiB here.
	body, contentType := multipartUpload(t, map[string]string{"gorilla.csrf.Token": token},
		"media", "film.mp4", video(65<<20))

	for _, declared := range []int64{int64(len(body)), -1} {
		rec, _ := send(handler, mediaUploadTarget, body, contentType, declared, cookies...)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/websites/1/media" {
			t.Errorf("length %d: status %d to %q; want 303 to the media page",
				declared, rec.Code, rec.Header().Get("Location"))
		}
		var flash string
		probe := httptest.NewRequest("GET", "/", nil)
		probe.AddCookie(cookies[0])
		sm.LoadAndSave(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			flash = sm.PopString(r.Context(), auth.SessionKeyFlashError)
		})).ServeHTTP(httptest.NewRecorder(), probe)
		if flash != "File too large or not selected" {
			t.Errorf("length %d: flash %q", declared, flash)
		}
		assertSpoolEmpty(t, spool, "an upload over the limit")
	}
}

// A page text is a form without files and may well be larger than what anybody
// is allowed to send: with a session it goes through, without one it does not.
func TestASignedInFormMayBeLargerThanAnAnonymousOne(t *testing.T) {
	handler, sm, database := uploadRouter(t)
	cookies, token := signedInUpload(t, handler, sm, database)
	const target = "/admin/websites/1/pages/new"
	const urlencoded = "application/x-www-form-urlencoded"
	body := []byte(url.Values{
		"gorilla.csrf.Token": {token},
		"title":              {"Lang"},
		"slug":               {"lang"},
		"status":             {"draft"},
		"content_markdown":   {strings.Repeat("Wort ", 400_000)},
	}.Encode())

	for _, declared := range []int64{int64(len(body)), -1} {
		rec, read := send(handler, target, body, urlencoded, declared)
		if rec.Code == http.StatusSeeOther && rec.Header().Get("Location") != "/admin/login" || rec.Code == http.StatusOK {
			t.Errorf("anonymous (length %d): status %d", declared, rec.Code)
		}
		if read > web.MaxFormBytes+1 {
			t.Errorf("anonymous (length %d): %d bytes read", declared, read)
		}
	}

	rec, _ := send(handler, target, body, urlencoded, int64(len(body)), cookies...)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("signed in: status %d — %s", rec.Code, rec.Body.String())
	}
	var stored int
	if err := database.Read.QueryRow(
		`SELECT COUNT(*) FROM pages WHERE website_id = 1 AND slug = 'lang'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 1 {
		t.Errorf("%d pages stored, want 1", stored)
	}
}

// htmx puts nothing into the page but a success, so a form over the limit has to
// be answered with one that carries the sentence to the notice area.
func TestAnHTMXFormOverTheLimitSaysSo(t *testing.T) {
	handler, sm, database := uploadRouter(t)
	cookies, _ := signedInUpload(t, handler, sm, database)
	body := []byte("content_markdown=" + strings.Repeat("a", web.MaxSignedInFormBytes))

	for _, who := range [][]*http.Cookie{cookies, nil} {
		req := httptest.NewRequest("POST", "/admin/websites/1/pages/new", bytes.NewReader(body))
		req.Host = "admin.test"
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		for _, c := range who {
			req.AddCookie(c)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK || rec.Header().Get("HX-Retarget") != "#flash-area" {
			t.Errorf("signed in %v: status %d, retargeted to %q", who != nil, rec.Code, rec.Header().Get("HX-Retarget"))
		}
		if !strings.Contains(rec.Body.String(), `class="flash flash--error"`) {
			t.Errorf("signed in %v: no notice: %q", who != nil, rec.Body.String())
		}
	}
}

// A website archive larger than ten media files is taken, from an
// administrator only, by way of a temporary file that is removed again.
func TestALargeWebsiteImportIsNotRefusedForItsSize(t *testing.T) {
	handler, sm, database := uploadRouter(t)
	spool := emptySpool(t)
	// The test router allows 1 MiB per media file.
	body, contentType := multipartUpload(t, nil, "bundle", "site.zip", make([]byte, 33<<20))

	admin := seedUser(t, handler, sm, database, "import-admin@test", "admin")
	rec, read := send(handler, "/admin/websites/import", body, contentType, int64(len(body)), admin)
	// No CSRF token is sent: the answer is that check's, after the whole body.
	if rec.Code != http.StatusForbidden || read != int64(len(body)) {
		t.Errorf("admin: status %d to %q after %d bytes; want the upload taken and the token asked for",
			rec.Code, rec.Header().Get("Location"), read)
	}
	assertSpoolEmpty(t, spool, "admin")

	editor := seedUser(t, handler, sm, database, "import-editor@test", "editor")
	rec, read = send(handler, "/admin/websites/import", body, contentType, int64(len(body)), editor)
	if rec.Code != http.StatusRequestEntityTooLarge || read != 0 {
		t.Errorf("editor: status %d after %d bytes; want 413 with nothing read", rec.Code, read)
	}
	assertSpoolEmpty(t, spool, "editor")
}
