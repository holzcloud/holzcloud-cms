// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/alexedwards/scs/v2"
)

// A second password prompt in front of the few actions that cannot be undone.
//
// The threat is not somebody guessing a password — it is the laptop left open
// in a shared office for two minutes. A session is a whole working day long
// because anything shorter makes people write their password on a note; the
// answer is not a shorter session but one question in front of the handful of
// buttons that destroy something.
//
// Deliberately few buttons. A confirmation that appears everywhere is a
// confirmation nobody reads, and then it protects nothing.

// SessionKeyElevated is when the password was last confirmed, as a Unix time.
const SessionKeyElevated = "elevated_at"

// ElevatedFor is how long one confirmation lasts.
//
// Long enough to delete three things in a row without typing it three times,
// short enough that the open laptop has stopped being a way in by the time
// somebody walks past.
const ElevatedFor = 15 * time.Minute

// MarkElevated records that the password was just confirmed.
func MarkElevated(sm *scs.SessionManager, ctx context.Context) {
	sm.Put(ctx, SessionKeyElevated, time.Now().Unix())
}

// Elevated reports whether the password was confirmed recently enough.
func Elevated(sm *scs.SessionManager, ctx context.Context) bool {
	at := sm.GetInt64(ctx, SessionKeyElevated)
	if at == 0 {
		return false
	}
	return time.Since(time.Unix(at, 0)) < ElevatedFor
}

// ConfirmPath is the screen that asks for the password again.
const ConfirmPath = "/admin/bestaetigen"

// RequireFreshPassword sends somebody to the confirmation screen when their
// password confirmation has gone stale.
//
// It does not hold the request and replay it afterwards. That would mean
// keeping a form — files and all — in the session, and the honest version is
// smaller: confirm, land back on the screen you came from, press the button
// again. It now works, because the confirmation is fresh.
//
// # An account that was never given a password cannot pass this
//
// A known gap, open on purpose and written here where it applies.
// An account the identity provider provisioned carries an Argon2id hash of a
// random secret nobody was ever told (forwardauth.go's randomSecret says so at
// its own site), so the actions behind this middleware — delete a website,
// delete a user, mint an AI key, remove a plugin, prune the protocol, and since
// 0.0.21 also switch a second factor off or renew recovery codes, upload or
// enable a plugin or template, change a user, import a website — are out of
// reach for it. Since an audit of 2026-11-10 the list is longer by the
// actions that hand an account to somebody else: create a user, issue an access
// link, end somebody's sessions, set somebody else's password, and replace a
// confirmed second factor (the last two asked inside their handler, through
// EnsureFreshPassword, because only the handler knows whether the question
// applies). Since 2026-11-12 it also covers opening the setup
// screen while a confirmed second factor exists: that screen writes and shows
// a new device's secret, the first half of moving the account to another
// phone, so it is asked inside its handler as well. Since 2027-01-01 the first
// factor is asked about too, in the same handler. deploy/DEPLOY.md names
// this under "Three things single sign-on does not do yet" and gives the way
// round: `holzcloud user passwd`.
//
// The cure is not a smaller version of this one. What should happen is a fresh
// authentication AT THE IDENTITY PROVIDER — the equivalent of authentik's
// re-authentication flow — and that is a conversation with the outpost, not a
// branch here. Nothing in this repository can exercise it: there is no identity
// provider in the test environment, and a guard that cannot be driven is a
// guard nobody should trust in front of an irreversible action.
//
// What must NOT be done, and is the reason this stays written down rather than
// quietly improved: exempting a single sign-on session from the confirmation.
// That would take the one question standing in front of the irreversible and
// remove it for exactly the accounts an operator did not create by hand.
//
// The first second factor of such an account is the one thing asked about only
// where it can be answered: a provisioned account in a session made through the
// identity provider sets it up without the question. A factor counts only on the
// password path, and nobody knows that account's password, so what is set up
// there opens nothing; asking would only keep the person from enrolling.
func RequireFreshPassword(sm *scs.SessionManager) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if EnsureFreshPassword(sm, w, r) {
				next.ServeHTTP(w, r)
			}
		})
	}
}

// hxRequestHeader is named rather than written out where it is added to Vary.
// tools/i18n collects the second argument of every method called Add as a
// sentence an operator reads, so a literal there would become the catalogue
// key "HX-Request" and open the gate on every catalogue.
const hxRequestHeader = "HX-Request"

// EnsureFreshPassword reports whether the password was confirmed recently
// enough. When it was not, it has already answered — the caller returns
// without writing anything more.
//
// The answer goes to the confirmation screen with the way back attached. A
// button that posts through htmx would have a 303 followed inside the request
// and the confirmation screen swapped into the list it came from, so htmx gets
// HX-Redirect with a 200, which it follows as a navigation. Both answers depend
// on the header, so Vary says so.
//
// The middleware above is this function in front of a handler; a handler that
// only sometimes needs the question — replacing a CONFIRMED second factor,
// setting somebody ELSE's password — calls it itself, where it knows.
func EnsureFreshPassword(sm *scs.SessionManager, w http.ResponseWriter, r *http.Request) bool {
	if Elevated(sm, r.Context()) {
		return true
	}
	// A screen asked for by a GET is the screen to come back to: a typed
	// address has no Referer, and the screen that asked is the one the person
	// wanted. A POST cannot be repeated from its address, so it goes back to the
	// page its button was on. Either way only a path inside the administration.
	back := backTo(r)
	if r.Method == http.MethodGet {
		back = SafeReturn(r.URL.RequestURI())
	}
	to := ConfirmPath + "?weiter=" + url.QueryEscape(back)
	w.Header().Add("Vary", hxRequestHeader)
	if r.Header.Get(hxRequestHeader) == "true" {
		w.Header().Set("HX-Redirect", to)
		w.WriteHeader(http.StatusOK)
		return false
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
	return false
}

// backTo is the screen to return to: the one the button was on.
//
// Only a path on this server. A Referer is a header anybody can set, and an
// address from a header that ends up in a redirect is how an open redirect is
// built.
func backTo(r *http.Request) string {
	ref := r.Referer()
	if ref == "" {
		return "/admin/"
	}
	u, err := url.Parse(ref)
	if err != nil || u.Path == "" || u.Host != r.Host {
		return "/admin/"
	}
	back := u.EscapedPath()
	if u.RawQuery != "" {
		back += "?" + u.RawQuery
	}
	return back
}

// SafeReturn narrows a target address to a path inside the administration, for
// the confirmation screen's "weiter" parameter.
func SafeReturn(raw string) string {
	if raw == "" {
		return "/admin/"
	}
	u, err := url.Parse(raw)
	// Absolute, protocol-relative, or anywhere outside the administration: back
	// to the start page. There is nothing else a stranger's address could be
	// good for here.
	//
	// The address goes back as it was written: the escaped path, not the
	// decoded one, in which a %3F would become the start of a query and a %2F
	// a separator. Both forms must lie inside the administration — a path that
	// only decodes to /admin/ is not an address of it.
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(u.Path, "/admin/") ||
		!strings.HasPrefix(u.EscapedPath(), "/admin/") {
		return "/admin/"
	}
	out := u.EscapedPath()
	if u.RawQuery != "" {
		out += "?" + u.RawQuery
	}
	return out
}

// SessionKeyReturnTo is the admin address somebody asked for before they were
// signed in, so that signing in leads there rather than to the start page.
//
// It matters most for the OAuth consent page: an assistant sends the operator
// to it with a dozen parameters, and a sign-in that forgets them ends the
// connection attempt without saying why.
const SessionKeyReturnTo = "return_to"

// RememberReturn records where a signed-out GET request wanted to go. Only a
// page is worth returning to; a POST cannot be repeated from its address.
func RememberReturn(sm *scs.SessionManager, r *http.Request) {
	if r.Method != http.MethodGet {
		return
	}
	target := SafeReturn(r.URL.RequestURI())
	if target == "/admin/" {
		return
	}
	sm.Put(r.Context(), SessionKeyReturnTo, target)
}

// PopReturn is where a completed sign-in goes: the remembered address, once,
// or the start page.
func PopReturn(sm *scs.SessionManager, ctx context.Context) string {
	return SafeReturn(sm.PopString(ctx, SessionKeyReturnTo))
}

// ReturnPending reports whether the remembered address begins with prefix,
// without using it up.
func ReturnPending(sm *scs.SessionManager, ctx context.Context, prefix string) bool {
	v := sm.GetString(ctx, SessionKeyReturnTo)
	return v != "" && len(v) >= len(prefix) && v[:len(prefix)] == prefix
}
