// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"
)

// setupForm is a complete first-run form for the given address.
func setupForm(email string) url.Values {
	return url.Values{
		"email":            {email},
		"password":         {"a long enough password"},
		"password_confirm": {"a long enough password"},
	}
}

// TestTwoSetupsAtOnceMakeOneAdmin holds both requests at the only write
// connection after they passed the users check, so that the race the check
// leaves open is not left to timing: both have seen an empty table, both have
// hashed, and both are waiting to insert.
func TestTwoSetupsAtOnceMakeOneAdmin(t *testing.T) {
	h, sm, database, _ := newTestAdmin(t)

	tx, err := database.Write.Begin()
	if err != nil {
		t.Fatal(err)
	}
	before := database.Write.Stats().WaitCount

	recs := make([]*httptest.ResponseRecorder, 2)
	var wg sync.WaitGroup
	for i, email := range []string{"first@example.com", "second@example.com"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// No t.Fatal here: this is not the test's goroutine.
			rec := httptest.NewRecorder()
			req := postForm("/admin/setup", setupForm(email), nil)
			sm.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := h.HandleSetup(w, r); err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
				}
			})).ServeHTTP(rec, req)
			recs[i] = rec
		}()
	}

	deadline := time.Now().Add(10 * time.Second)
	for database.Write.Stats().WaitCount < before+2 {
		if time.Now().After(deadline) {
			_ = tx.Rollback()
			t.Fatal("both setup requests never reached the writer; the test cannot hold them there")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	wg.Wait()

	var created, refused int
	for _, rec := range recs {
		switch {
		case rec.Code == http.StatusSeeOther && rec.Header().Get("Location") == "/admin/":
			created++
		case rec.Code == http.StatusNotFound:
			refused++
			if c := rec.Header().Values("Set-Cookie"); len(c) != 0 {
				t.Errorf("the refused setup was given a session: %v", c)
			}
		default:
			t.Errorf("unexpected answer %d %q: %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
		}
	}
	if created != 1 || refused != 1 {
		t.Errorf("%d created and %d refused, want one of each", created, refused)
	}

	var n int
	var role string
	if err := database.Read.QueryRow(`SELECT COUNT(*), COALESCE(MAX(role), '') FROM users`).Scan(&n, &role); err != nil {
		t.Fatal(err)
	}
	if n != 1 || role != "admin" {
		t.Errorf("users: %d rows, role %q; want exactly one administrator", n, role)
	}
}

// TestASetupAfterTheFirstAccountIs404 is the sequential guard.
func TestASetupAfterTheFirstAccountIs404(t *testing.T) {
	h, sm, database, _ := newTestAdmin(t)

	first := serve(t, h, sm, h.HandleSetup, postForm("/admin/setup", setupForm("first@example.com"), nil))
	if first.Code != http.StatusSeeOther {
		t.Fatalf("the first setup answered %d, want 303", first.Code)
	}
	second := serve(t, h, sm, h.HandleSetup, postForm("/admin/setup", setupForm("second@example.com"), nil))
	if second.Code != http.StatusNotFound {
		t.Errorf("a second setup answered %d, want 404", second.Code)
	}
	var n int
	if err := database.Read.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&n); err != nil || n != 1 {
		t.Errorf("users: %d (%v), want 1", n, err)
	}
}
