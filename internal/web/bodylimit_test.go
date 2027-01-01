// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// countingBody counts what is read from a request body, which is what the
// declared-length and the unknown-length refusals are held to.
type countingBody struct {
	r    io.Reader
	read int64
}

func (c *countingBody) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += int64(n)
	return n, err
}

func (c *countingBody) Close() error { return nil }

// spoolDir points TMPDIR at an empty directory and returns it, so that a test
// can see every temporary file the multipart parser leaves behind.
func spoolDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

func assertNoSpool(t *testing.T, dir string) {
	t.Helper()
	left, err := filepath.Glob(filepath.Join(dir, "multipart-*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range left {
		info, err := os.Stat(name)
		if err == nil {
			t.Errorf("temporary file left behind: %s (%d bytes)", name, info.Size())
		}
	}
}

// fileForm builds a multipart body with one file of size bytes.
func fileForm(t *testing.T, size int) (body []byte, contentType string) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	part, err := w.CreateFormFile("file", "data.bin")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(bytes.Repeat([]byte("a"), size)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), w.FormDataContentType()
}

// post builds a request whose body is counted. A declared length of -1 is what
// a chunked request looks like.
func post(method string, body []byte, contentType string, declared int64) (*http.Request, *countingBody) {
	counted := &countingBody{r: bytes.NewReader(body)}
	req := httptest.NewRequest(method, "/admin/anything", nil)
	req.Body = counted
	req.ContentLength = declared
	req.Header.Set("Content-Type", contentType)
	return req, counted
}

type nextRecorder struct{ called bool }

func (n *nextRecorder) ServeHTTP(http.ResponseWriter, *http.Request) { n.called = true }

func TestLimitBodyRefusesADeclaredLengthWithoutReading(t *testing.T) {
	dir := spoolDir(t)
	body, contentType := fileForm(t, MaxFormBytes)
	for _, ct := range []string{contentType, "application/x-www-form-urlencoded", "application/json"} {
		next := &nextRecorder{}
		req, counted := post("POST", body, ct, int64(len(body)))
		rec := httptest.NewRecorder()
		LimitBody(nil)(next).ServeHTTP(rec, req)

		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("%s: status %d; want 413", ct, rec.Code)
		}
		if next.called {
			t.Errorf("%s: next was called", ct)
		}
		if counted.read != 0 {
			t.Errorf("%s: %d bytes of the body were read; want none", ct, counted.read)
		}
	}
	assertNoSpool(t, dir)
}

func TestLimitBodyStopsReadingAnUnknownLength(t *testing.T) {
	dir := spoolDir(t)
	body, contentType := fileForm(t, 40<<20)
	next := &nextRecorder{}
	req, counted := post("POST", body, contentType, -1)
	rec := httptest.NewRecorder()
	LimitBody(nil)(next).ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d; want 413", rec.Code)
	}
	if next.called {
		t.Error("next was called")
	}
	if counted.read > MaxFormBytes+1 {
		t.Errorf("%d bytes read; want at most %d", counted.read, MaxFormBytes+1)
	}
	assertNoSpool(t, dir)
}

func TestLimitBodyAppliesToEveryMethod(t *testing.T) {
	body, contentType := fileForm(t, MaxFormBytes)
	next := &nextRecorder{}
	req, _ := post("GET", body, contentType, -1)
	rec := httptest.NewRecorder()
	LimitBody(nil)(next).ServeHTTP(rec, req)

	if rec.Code != http.StatusRequestEntityTooLarge || next.called {
		t.Errorf("GET: status %d, next called %t; want 413 and not called", rec.Code, next.called)
	}
}

func TestLimitBodyRaisesTheLimitForMultipartOnly(t *testing.T) {
	rule := func(*http.Request) BodyRule { return BodyRule{Limit: 4 << 20} }

	body, contentType := fileForm(t, 2<<20)
	next := &nextRecorder{}
	req, _ := post("POST", body, contentType, int64(len(body)))
	rec := httptest.NewRecorder()
	LimitBody(rule)(next).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !next.called {
		t.Errorf("multipart under the route's limit: status %d, next called %t", rec.Code, next.called)
	}

	next = &nextRecorder{}
	req, _ = post("POST", bytes.Repeat([]byte("a"), 2<<20), "application/x-www-form-urlencoded", 2<<20)
	rec = httptest.NewRecorder()
	LimitBody(rule)(next).ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge || next.called {
		t.Errorf("urlencoded on the same address: status %d, next called %t; want 413", rec.Code, next.called)
	}
}

// A body that is not multipart is limited and left unparsed, so that the
// handler gets the error of its own read.
func TestLimitBodyLeavesOtherBodiesToTheHandler(t *testing.T) {
	var readErr error
	var read int
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.PostForm != nil {
			t.Error("the body was parsed before the handler")
		}
		data, err := io.ReadAll(r.Body)
		read, readErr = len(data), err
	})
	req, _ := post("POST", bytes.Repeat([]byte("a"), 2<<20), "application/x-www-form-urlencoded", -1)
	LimitBody(nil)(next).ServeHTTP(httptest.NewRecorder(), req)

	if readErr == nil || read > MaxFormBytes {
		t.Errorf("read %d bytes, err %v; want an error at %d", read, readErr, MaxFormBytes)
	}
}

func TestLimitBodyAnswersWithTheRulesHandler(t *testing.T) {
	rule := func(*http.Request) BodyRule {
		return BodyRule{TooLarge: http.RedirectHandler("/back", http.StatusSeeOther)}
	}
	body, contentType := fileForm(t, MaxFormBytes)
	for _, declared := range []int64{int64(len(body)), -1} {
		next := &nextRecorder{}
		req, _ := post("POST", body, contentType, declared)
		rec := httptest.NewRecorder()
		LimitBody(rule)(next).ServeHTTP(rec, req)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/back" || next.called {
			t.Errorf("declared %d: status %d to %q, next called %t", declared, rec.Code,
				rec.Header().Get("Location"), next.called)
		}
	}
}

type ctxKey struct{}

func TestLimitBodyRemovesTheTemporaryFiles(t *testing.T) {
	const size = 33 << 20
	rule := func(*http.Request) BodyRule { return BodyRule{Limit: 40 << 20} }
	body, contentType := fileForm(t, size)

	for _, panics := range []bool{false, true} {
		dir := spoolDir(t)
		var got int64
		spooled := false
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// A later middleware works on a copy of the request, as the CSRF
			// protection does.
			r = r.WithContext(context.WithValue(r.Context(), ctxKey{}, 1))
			file, _, err := r.FormFile("file")
			if err != nil {
				t.Errorf("FormFile: %v", err)
				return
			}
			defer file.Close()
			got, err = io.Copy(io.Discard, file)
			if err != nil {
				t.Errorf("read the file: %v", err)
			}
			names, _ := filepath.Glob(filepath.Join(dir, "multipart-*"))
			spooled = len(names) > 0
			if panics {
				panic("handler failed")
			}
		})

		req, _ := post("POST", body, contentType, int64(len(body)))
		recovered := func() (value any) {
			defer func() { value = recover() }()
			LimitBody(rule)(next).ServeHTTP(httptest.NewRecorder(), req)
			return nil
		}()

		if panics && recovered != "handler failed" {
			t.Errorf("the panic did not go on: %v", recovered)
		}
		if got != size {
			t.Errorf("panics=%t: read %d bytes of the file; want %d", panics, got, size)
		}
		if !spooled {
			t.Errorf("panics=%t: nothing was spooled, so this test proves nothing", panics)
		}
		assertNoSpool(t, dir)
	}
}

func TestLimitBodyPassesAnUnreadableFormOn(t *testing.T) {
	dir := spoolDir(t)

	// A broken first part with a well-formed one behind it: a second attempt to
	// parse, which would skip to the next boundary, must find nothing to read.
	// Otherwise a copy of the request would write temporary files that nobody
	// here knows about. The short lines in between are longer than the parser
	// reads ahead, so that the second part is still unread after the first
	// attempt.
	const boundary = "xyz"
	broken := "--" + boundary + "\r\nno colon in this header\r\n\r\n" +
		strings.Repeat("x\r\n", 8<<10) +
		"--" + boundary + "\r\n" +
		`Content-Disposition: form-data; name="file"; filename="a.bin"` + "\r\n\r\n" +
		strings.Repeat("a", 2<<20) + "\r\n--" + boundary + "--\r\n"

	rule := func(*http.Request) BodyRule { return BodyRule{Limit: 40 << 20} }
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		called = true
		if r.MultipartForm != nil {
			t.Error("MultipartForm is set for an unreadable form")
		}
		again := r.WithContext(r.Context())
		if err := again.ParseMultipartForm(1); err == nil {
			t.Error("a second parse succeeded")
		}
		if again.MultipartForm != nil && len(again.MultipartForm.File) > 0 {
			t.Error("a second parse found a file")
		}
	})
	req, _ := post("POST", []byte(broken), "multipart/form-data; boundary="+boundary, int64(len(broken)))
	LimitBody(rule)(next).ServeHTTP(httptest.NewRecorder(), req)

	if !called {
		t.Fatal("next was not called")
	}
	assertNoSpool(t, dir)
}
