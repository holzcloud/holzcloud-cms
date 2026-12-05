// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package page

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
)

// cheapParams keep the tests fast; the real ones are tuned for the server.
var cheapParams = auth.Argon2Params{
	Memory: 8, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32,
}

func TestProtectingAPageStoresOnlyAHash(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	p := seed(t, s, ws, "Preisliste", "preisliste", "Nur für Händler", "published")

	if err := s.SetAccess(ctx, p.ID, AccessUpdate{
		Protected: true, Password: "holz2026", Hint: "Steht im Anschreiben.",
	}, cheapParams); err != nil {
		t.Fatalf("SetAccess: %v", err)
	}

	stored, _ := s.GetPage(ctx, p.ID)
	if !stored.Protected() {
		t.Fatal("the page is not protected")
	}
	// One careless copy of the database file must not expose every protected
	// page at once.
	if stored.AccessPassword == "holz2026" {
		t.Fatal("the password is stored in the clear")
	}
	if !checks(stored, "holz2026") {
		t.Error("the right password does not open the page")
	}
	if checks(stored, "holz2025") {
		t.Error("a wrong password opens the page")
	}
	if stored.AccessHint != "Steht im Anschreiben." {
		t.Errorf("hint = %q", stored.AccessHint)
	}
}

func TestAnEmptyPasswordKeepsTheExistingOne(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	p := seed(t, s, ws, "Preisliste", "preisliste", "x", "published")

	if err := s.SetAccess(ctx, p.ID, AccessUpdate{Protected: true, Password: "holz2026"},
		cheapParams); err != nil {
		t.Fatalf("SetAccess: %v", err)
	}
	// Changing only the hint must not require retyping the password — and a
	// form that echoed the old one back would put it in the page source.
	if err := s.SetAccess(ctx, p.ID, AccessUpdate{Protected: true, Hint: "Neuer Hinweis"},
		cheapParams); err != nil {
		t.Fatalf("second SetAccess: %v", err)
	}

	stored, _ := s.GetPage(ctx, p.ID)
	if !checks(stored, "holz2026") {
		t.Error("the password was lost when only the hint changed")
	}
	if stored.AccessHint != "Neuer Hinweis" {
		t.Errorf("hint = %q", stored.AccessHint)
	}
}

func TestProtectingWithoutEverSettingAPasswordIsRefused(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	p := seed(t, s, ws, "Preisliste", "preisliste", "x", "published")

	// Otherwise the page would claim to be protected while letting everyone in.
	err := s.SetAccess(ctx, p.ID, AccessUpdate{Protected: true}, cheapParams)
	if !errors.Is(err, ErrNoPagePassword) {
		t.Fatalf("err = %v, want ErrNoPagePassword", err)
	}
	stored, _ := s.GetPage(ctx, p.ID)
	if stored.Protected() {
		t.Error("the page reports itself protected with no password")
	}
}

func TestAShortPasswordIsRefused(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	p := seed(t, s, ws, "Preisliste", "preisliste", "x", "published")

	err := s.SetAccess(ctx, p.ID, AccessUpdate{Protected: true, Password: "holz"}, cheapParams)
	if !errors.Is(err, ErrPagePasswordTooShort) {
		t.Fatalf("err = %v, want ErrPagePasswordTooShort", err)
	}
}

func TestUnprotectingClearsTheSecret(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()
	p := seed(t, s, ws, "Preisliste", "preisliste", "x", "published")

	if err := s.SetAccess(ctx, p.ID, AccessUpdate{Protected: true, Password: "holz2026"},
		cheapParams); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAccess(ctx, p.ID, AccessUpdate{Protected: false}, cheapParams); err != nil {
		t.Fatalf("SetAccess off: %v", err)
	}

	stored, _ := s.GetPage(ctx, p.ID)
	if stored.Protected() || stored.AccessPassword != "" {
		t.Error("the hash survived switching protection off")
	}
	// A password that guards nothing is a secret with no purpose and a copy of
	// it in every backup from now on.
	if checks(stored, "holz2026") {
		t.Error("the old password still opens the page")
	}
}

func TestHasProtected(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()

	res, err := s.DB.Write.Exec(`INSERT INTO websites (name, description) VALUES ('Other', '')`)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := res.LastInsertId()

	has := func(id int64) bool {
		t.Helper()
		got, err := s.HasProtected(ctx, id)
		if err != nil {
			t.Fatalf("HasProtected: %v", err)
		}
		return got
	}

	if has(ws) {
		t.Fatal("a website with no protected page reports one")
	}

	p := seed(t, s, ws, "Preisliste", "preisliste", "x", "draft")
	if has(ws) {
		t.Fatal("an unprotected page counts as protected")
	}

	if err := s.SetAccess(ctx, p.ID, AccessUpdate{Protected: true, Password: "holz2026"}, cheapParams); err != nil {
		t.Fatal(err)
	}
	if !has(ws) {
		t.Error("a protected draft does not count (the text must name the cookie before the page goes live)")
	}
	if has(other) {
		t.Error("the protected page of one website counts for another")
	}

	if err := s.TrashPage(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if has(ws) {
		t.Error("a protected page in the wastebasket still counts")
	}

	q := seed(t, s, ws, "Intern", "intern", "x", "published")
	if err := s.SetAccess(ctx, q.ID, AccessUpdate{Protected: true, Password: "holz2026"}, cheapParams); err != nil {
		t.Fatal(err)
	}
	if !has(ws) {
		t.Fatal("a protected published page does not count")
	}
	if err := s.SetAccess(ctx, q.ID, AccessUpdate{Protected: false}, cheapParams); err != nil {
		t.Fatal(err)
	}
	if has(ws) {
		t.Error("a page whose protection was switched off still counts")
	}
}

func TestAProtectedPageIsServedButNeverListed(t *testing.T) {
	s, ws := newTestStore(t)
	ctx := context.Background()

	open := seed(t, s, ws, "Über uns", "ueber-uns", "Möbel aus Eiche", "published")
	secret := seed(t, s, ws, "Händlerpreise", "haendlerpreise", "Möbel zum Einkaufspreis", "published")
	if err := s.SetAccess(ctx, secret.ID, AccessUpdate{Protected: true, Password: "holz2026"},
		cheapParams); err != nil {
		t.Fatal(err)
	}

	// Still reachable by address: that is what the gate is in front of.
	got, err := s.GetPublishedPage(ctx, ws, "haendlerpreise")
	if err != nil || got == nil {
		t.Fatalf("the protected page is not reachable at all: %v %v", got, err)
	}

	// But its title and excerpt are exactly what the password holds back, so
	// they must not appear in a sitemap, a listing or a search result.
	entries, err := s.ListPublishedForSitemap(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Slug == "haendlerpreise" {
			t.Error("a protected page is in the sitemap")
		}
	}

	recent, err := s.ListRecentPublished(ctx, ws, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range recent {
		if p.Slug == "haendlerpreise" {
			t.Error("a protected page is in the feed listing")
		}
	}

	hits, err := s.SearchPages(ctx, ws, "Möbel", false, 10)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range hits {
		if h.Page.Slug == "haendlerpreise" {
			t.Error("a protected page turns up in the search")
		}
	}
	if len(hits) == 0 {
		t.Errorf("the search found nothing at all, so it proves nothing (%q exists)", open.Slug)
	}
}

// checks is CheckPagePassword where the answer is all the test wants.
func checks(p *Page, submitted string) bool {
	ok, err := CheckPagePassword(p, submitted)
	if err != nil {
		panic(err)
	}
	return ok
}

// A server that has no Argon2 slot free cannot say whether the password is
// right, and must not say that it is wrong.
func TestCheckPagePasswordReportsABusyGate(t *testing.T) {
	hash, err := auth.HashPassword("holz2026", cheapParams)
	if err != nil {
		t.Fatal(err)
	}
	p := &Page{Access: "password", AccessPassword: hash}

	gate := auth.NewGate(1, time.Millisecond, time.Millisecond)
	release, err := gate.Acquire(0)
	if err != nil {
		t.Fatal(err)
	}
	previous := auth.SetArgon2Gate(gate)
	t.Cleanup(func() { auth.SetArgon2Gate(previous) })

	ok, err := CheckPagePassword(p, "holz2026")
	if ok || !errors.Is(err, auth.ErrBusy) {
		t.Fatalf("busy gate: ok=%v err=%v, want false and ErrBusy", ok, err)
	}

	release()
	if ok, err := CheckPagePassword(p, "holz2026"); !ok || err != nil {
		t.Errorf("free gate, right password: ok=%v err=%v", ok, err)
	}

	// A damaged stored hash still means "this password does not open the page".
	broken := &Page{Access: "password", AccessPassword: "not-a-hash"}
	if ok, err := CheckPagePassword(broken, "holz2026"); ok || err != nil {
		t.Errorf("malformed hash: ok=%v err=%v, want false and nil", ok, err)
	}
}
