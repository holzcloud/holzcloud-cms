// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/activity"
	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/user"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// Turning the proxy's claim about a person into a signed-in session.
//
// internal/web/forwardauth.go decides whether a claim may be believed at all;
// by the time this file runs, that question is settled and the identity is in
// the request context. What is left is the second question, and it is a
// different one: which account in this installation is that person, and how
// does the session come to say so.
//
// The answer goes through the funnel the password form goes through and adds
// nothing of its own. A middleware that put user_id into the session itself
// would work perfectly and would be invisible in /admin/protokoll — and the
// protocol is the one place an operator looks when something changed and
// nobody admits to it.

// The reasons a forward-auth sign-in is refused. They are codes for the server
// log and never sentences on a screen: nobody is shown a refusal here, they are
// shown the ordinary login form.
//
// They reach the protocol as well, in the metadata of the
// auth.login_fail row. An operator reading /admin/protokoll used to see that
// somebody had been turned away and nothing about why, and the answer was in a
// file on the server they may not have.
const (
	ssoRefuseNoEmail         = "no_email"
	ssoRefuseNonASCII        = "non_ascii_email"
	ssoRefuseNoAccount       = "no_account"
	ssoRefuseNotLinked       = "not_linked"
	ssoRefuseProvisionFailed = "provisioning_failed"
	ssoRefuseNoWebsiteGroup  = "no_website_group"
	ssoRefuseSyncFailed      = "rights_sync_failed"
	// ssoRefuseSubjectMismatch is an OpenID Connect sign-in under the username
	// of an account that remembers another sub. Either the username was given
	// to somebody else, or the provider changed how it makes subs; the operator
	// decides which, with `holzcloud user sso -reset-subject`.
	ssoRefuseSubjectMismatch = "subject_mismatch"
	// ssoRefuseRenewFailed is the session store refusing to rotate a token.
	// Not the person's fault and not the proxy's, and it used to be the only
	// refusal that reached no protocol row at all.
	ssoRefuseRenewFailed = "session_renew_failed"
)

// errSSOEmptyAddress is returned when provisioning is asked to create an
// account for an identity carrying no address.
//
// It is a sentinel rather than an ad-hoc errors.New for one reason worth
// stating, because the reason is a test and not a style. Three independent
// layers refuse the empty address today: step 4 of ForwardAuthSignIn, the guard
// in provisionSSOUser, and user.Store.Create's own "email is required". Remove
// any one of them and the other two still refuse, so no behavioural test can
// tell which of the three is doing the work — a guard whose removal nothing
// notices reads as tidiness and gets deleted by the next person tidying.
//
// Naming the error lets provisioning's own guard be asserted with errors.Is,
// so its removal is red on its own rather than only when all three go.
var errSSOEmptyAddress = errors.New("provision: an identity with no address")

// errSSONoWebsiteGroup is returned when an editor's groups map to no website
// this installation has been configured to know about.
//
// It is a sentinel for the same reason errSSOEmptyAddress is one: the refusal it
// names is observably identical to the other refusals from outside — no session,
// one auth.login_fail row, the password form — so without a name no test could
// say which branch produced it, and the caller could not give the server log a
// reason code that distinguishes an operator's misconfiguration from a database
// that stopped answering.
var errSSONoWebsiteGroup = errors.New("sync: no group maps to a configured website")

// ForwardAuthSignIn signs in the account the proxy's identity names.
//
// It is a method on *Handler and not a free function taking its dependencies,
// for one reason that is not convenience. The sign-in funnel is unexported, and
// this path is required to go through it; a free function would have to export
// it or write it a second time, and writing it a second time is how the
// protocol row goes missing.
//
// completeLogin is the single place a session becomes signed in, and after this
// file it has four callers: the password form, the second factor, first-run
// setup, and here.
//
// The order of the body is the design, not a sequence that happened:
//
//  1. the switch, so that with single sign-on off nothing below runs at all;
//  2. the identity, from the context and never from a header;
//  3. an already signed-in session, which is left exactly as it is;
//  4. the address rule, which refuses rather than guesses;
//  5. the account lookup, by the remembered sub where there is one and by the
//     username otherwise, and — only if the operator switched it on — the
//     creation of the account it did not find, together with the one website
//     assignment that account is allowed; then, with a sub, the check that the
//     account is that identity's;
//  6. the rights, re-derived from the identity provider's groups on every
//     sign-in, so that the role reaching the session is the synchronised one and
//     never the stale one — and so that an editor whose groups map to no
//     configured website is refused rather than emptied;
//  7. the token rotation, before anything is put in the session;
//  8. the funnel.
//
// It writes no status of its own on any path and calls the next handler exactly
// once. A refusal is the ordinary password form, because the way back into the
// admin must not die with the proxy — and it is deliberately not a 403.
//
// It also does not authorise anything. RequireAuth, RequireSecondFactor,
// RequireAdmin and RequireWebsiteAccess all run behind it, unchanged, on the
// session it wrote; removing this one call from the chain is how the whole
// feature is switched off in an emergency.
func (h *Handler) ForwardAuthSignIn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 1. The switch. The first line of defence of the password path and
		// the cheapest one.
		//
		// Switched off, this path signs nobody in, and it ends every session it
		// signed in before. Such a session is exempt from the second factor and
		// lives in SQLite for a day, so an operator who switches single sign-on
		// off because they no longer trust the proxy would otherwise keep every
		// administrator session that proxy made.
		if h.cfg == nil || !h.cfg.SSOEnabled {
			if h.sm.GetBool(r.Context(), auth.SessionKeyViaSSO) {
				h.endSSOSession(r, "sso_disabled")
			}
			next.ServeHTTP(w, r)
			return
		}

		// 2. The identity arrives in the context. It cannot arrive in a header:
		// the middleware in internal/web deletes every spelling of every
		// identity header on every path, so there is nothing left to read even
		// for code that tried.
		ident, ok := web.IdentityFromContext(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}

		// 3. A session that is already signed in is not signed in again.
		//
		// This is not an optimisation. Without it every request would rotate
		// the token and write a sign-in row, and /admin/protokoll would become
		// one row per page view; and somebody signed in by password on a shared
		// machine would be silently swapped for whoever the proxy last
		// asserted. A password session is therefore left exactly as it is.
		//
		// A single sign-on session is different, because it is only ever as
		// good as what the identity provider vouches for now. It used to be
		// left alone as well, and a demotion there reached it only when the CMS
		// session expired — up to a day — while DEPLOY.md promised the next
		// sign-in. So: vouched for somebody else,
		// the session ends and this request becomes a fresh sign-in for whoever
		// that is; vouched for the same identity, the rights are re-applied —
		// which writes nothing unless something changed — and a refusal ends
		// the session.
		if uid := h.sm.GetInt64(r.Context(), auth.SessionKeyUserID); uid != 0 {
			if !h.sm.GetBool(r.Context(), auth.SessionKeyViaSSO) {
				next.ServeHTTP(w, r)
				return
			}
			if h.sm.GetString(r.Context(), auth.SessionKeySSOUsername) == ident.Username {
				if !h.refreshSSOSession(r, uid, ident) {
					h.endSSOSession(r, "rights_refused")
				}
				next.ServeHTTP(w, r)
				return
			}
			h.endSSOSession(r, "identity_changed")
		}

		// 4.–8. Everything that turns an identity into a signed-in account, in
		// the order described above. It is shared with the OpenID Connect
		// sign-in (oidc.go), which reaches the same question by another road.
		if !h.signInIdentity(r, ident) {
			next.ServeHTTP(w, r)
			return
		}
		// After the funnel, which removes both marks from every sign-in it
		// completes.
		h.sm.Put(r.Context(), auth.SessionKeyViaSSO, true)
		h.sm.Put(r.Context(), auth.SessionKeySSOUsername, ident.Username)

		// The original request continues rather than being redirected: the
		// session manager commits at the end of the request and the values are
		// already visible to the authentication middleware further in, so the
		// person lands on the page they asked for.
		next.ServeHTTP(w, r)
	})
}

// signInIdentity is steps 4 to 8 of ForwardAuthSignIn: the address rule, the
// account, the rights from the groups, the token rotation and the funnel. It
// reports whether the session is now signed in; every refusal has been logged
// and recorded by the time it returns false, and nothing is written to the
// response on any path.
//
// Two callers, and the same answer for both: the forward-auth middleware, and
// the OpenID Connect callback. Which of the two it was travels in the request
// context (viaOf) and reaches every protocol row as "via".
func (h *Handler) signInIdentity(r *http.Request, ident *web.Identity) bool {
	// 4. The address rule.
	//
	// The identity is the username (X-authentik-username or the token's
	// claim), and the account is the one linked to it (users.sso_username,
	// step 5) — until a first OpenID Connect sign-in has remembered its issuer
	// and sub, which decide for that way in from then on. The address is still
	// needed, twice: a provisioned account is created with it, and an
	// address that already belongs to an account turns into a refusal
	// rather than into a second account. Until migration 00053 the address
	// was the account key itself, because the users schema was deliberately
	// left unchanged at first and the address was its only
	// unique key — and whoever could make the identity provider emit an
	// administrator's address became that administrator.
	//
	// That column is declared UNIQUE COLLATE NOCASE, and SQLite's NOCASE
	// folds ASCII only. Go's strings.ToLower folds all of Unicode. Where
	// the two disagree the database considers Müller@example.com and //nolint:german — the pair of addresses is the example
	// müller@example.com to be two distinct rows — two accounts, and in the //nolint:german — the pair of addresses is the example
	// worst case two administrators — while a Go-side match would happily //nolint:german — the pair of addresses is the example
	// pick one of them. So an address carrying any byte above 0x7F is
	// refused with a named reason instead of matched. Folding it by hand
	// would be a second definition of identity standing beside the
	// database's own, which is exactly the disagreement being avoided.
	email := strings.ToLower(strings.TrimSpace(ident.Email))
	if email == "" {
		h.refuseSSO(r, ident, email, ssoRefuseNoEmail)
		return false
	}
	if !isASCII(email) {
		h.refuseSSO(r, ident, email, ssoRefuseNonASCII)
		return false
	}

	// 5. The account linked to this identity, and never the one that
	// merely carries the address the identity arrived with. The lookup
	// itself creates nothing; whether the absence of a row becomes a
	// refusal or a new account is decided by the branch below it, and by
	// one setting that is off by default.
	//
	// The sub comes first: a person renamed at the provider keeps the account,
	// even if the new name is linked to somebody else's. Forward
	// authentication carries none and GetBySSOSubject answers nothing for it.
	u, err := h.users.GetBySSOSubject(r.Context(), ident.Issuer, ident.Subject)
	if err == nil && u == nil {
		u, err = h.users.GetBySSOUsername(r.Context(), ident.Username)
	}
	if err != nil {
		// A database that cannot answer must not turn into a sign-in. No
		// protocol row is attempted here: the store that would write it
		// sits on the same database that just failed to answer.
		slog.Error("single sign-on account lookup", "via", viaOf(r), "err", err, "username", ident.Username)
		return false
	}
	if u == nil {
		// 5a. An address that belongs to an account is not an invitation.
		//
		// Either the account was made by hand and nobody linked it — an
		// operator does that on purpose, with `holzcloud user sso` —, or it
		// is linked to another identity. Both are refusals, and provisioning
		// must not run for either: linking an account to the first identity
		// that arrives with its address would let whoever is quicker on the
		// day single sign-on is switched on decide the link.
		taken, err := h.users.GetByEmail(r.Context(), email)
		if err != nil {
			slog.Error("single sign-on address lookup", "via", viaOf(r), "err", err, "username", ident.Username)
			return false
		}
		if taken != nil {
			h.refuseSSO(r, ident, email, ssoRefuseNotLinked)
			return false
		}

		// 5b. Provisioning, and the one seam this whole plan exists for.
		//
		// NewWebsiteAccessLookup (internal/admin/handler.go) ends with
		//
		//     return assigned == 0 || mine > 0
		//
		// "no assignment means every website". That is deliberate and it is
		// right: internal/user/rights.go says in its package comment that
		// anything else would have made the migration which introduced
		// website assignment lock everybody out, and it is why an
		// installation that never uses the feature never has to know it
		// exists. It is correct for every account an operator creates by
		// hand.
		//
		// It inverts the moment accounts are created automatically,
		// because a freshly created account has zero rows in user_websites
		// *by construction*. Without an assignment written for it, the
		// first stranger the identity provider authenticates becomes an
		// editor of every website in the installation.
		//
		// NewWebsiteAccessLookup is not changed to fix this. Changing it
		// would lock out every existing editor, which is the same failure
		// arriving from the other side. Three things stand in its place:
		// provisioning is off unless the operator switched it on; with it
		// on, the process refuses to start without a default website that
		// exists; and the account is given that website in the same
		// function that creates it.
		//
		// That last one is why the assignment is written here rather than
		// left to the group synchronisation. Between a
		// created account and its first assignment there must be no
		// request, no error path and no later step — an account that
		// exists with zero rows in user_websites is the vulnerability
		// itself, for however long it exists. The two lines cannot be
		// separated, which is what provisionSSOUser is for.
		if !h.cfg.SSOProvision {
			h.refuseSSO(r, ident, email, ssoRefuseNoAccount)
			return false
		}
		u, err = h.provisionSSOUser(r, ident, email)
		if err != nil {
			// A refusal, not a status, and not a half-made account: see
			// the compensation in provisionSSOUser.
			//
			// This branch does write a protocol row, unlike the lookup
			// failure above it. The commonest way to arrive here is not a
			// database that has stopped answering but a
			// HOLZCLOUD_SSO_DEFAULT_WEBSITE naming a website that has since
			// been deleted — the database is healthy and the operator needs
			// to see that somebody was turned away. Store.Log never returns
			// an error by design, so even in the other case this cannot
			// turn a refusal into a 500.
			slog.Error("single sign-on provisioning", "via", viaOf(r), "err", err, "username", ident.Username)
			h.refuseSSO(r, ident, email, ssoRefuseProvisionFailed)
			return false
		}
	}

	// 5c. The account has to be this identity's. Before the rights, so that
	// somebody who merely has the username changes nothing.
	if ident.Subject != "" && !h.pinIdentity(r, u, ident, email) {
		return false
	}

	// 6. The rights, from the groups, every time.
	//
	// Before the rotation and before the funnel, because completeLogin is
	// handed a role and that role has to be the synchronised one: a session
	// carrying the role the account had *before* this request would let a
	// demotion at the identity provider take effect one sign-in late, which
	// is precisely what must not happen.
	role, err := h.syncRightsFromGroups(r.Context(), r, u, ident)
	if err != nil {
		// A refused sign-in, not a server error and not a status. The
		// commonest way to arrive here is an editor whose last website
		// group was removed at the identity provider — the operator meant
		// to take their access away, and the refusal is what that looks
		// like from here.
		reason := ssoRefuseSyncFailed
		if errors.Is(err, errSSONoWebsiteGroup) {
			reason = ssoRefuseNoWebsiteGroup
		}
		slog.Warn("single sign-on rights synchronisation refused the sign-in", "via", viaOf(r),
			"err", err, "reason", reason, "user_id", u.ID, "username", ident.Username)
		h.refuseSSO(r, ident, email, reason)
		return false
	}

	// 7. Rotate session ID BEFORE setting values (prevents session
	// fixation). A failed rotation is a refused sign-in and never a
	// sign-in on the old token.
	if err := h.sm.RenewToken(r.Context()); err != nil {
		slog.Error("single sign-on renew session token", "via", viaOf(r), "err", err, "user_id", u.ID)
		// And in the protocol. This was
		// the one refusal that reached the file and nothing else: somebody
		// who could not sign in, and an operator reading the screen with no
		// sign that anything had happened. It goes through refuseSSO like
		// every other refusal, so it is throttled like every other refusal
		// too — a session store that cannot rotate will fail on every
		// request.
		h.refuseSSO(r, ident, email, ssoRefuseRenewFailed)
		return false
	}

	// 8. The mark, then the funnel. The synchronised role and the stored
	// address, not the header's: the session and the protocol row must name
	// the account, and the header only claimed to.
	h.completeLogin(r, u.ID, role, u.Email)
	return true
}

// pinIdentity checks that the account is the one of this issuer and sub, and
// remembers them on the first sign-in that carries them. It reports false when
// the sign-in has to be refused; that refusal is logged and recorded.
func (h *Handler) pinIdentity(r *http.Request, u *user.User, ident *web.Identity, email string) bool {
	pinned, err := h.users.PinSSOSubject(r.Context(), u.ID, ident.Issuer, ident.Subject)
	if errors.Is(err, user.ErrSSOSubjectMismatch) {
		h.refuseSSO(r, ident, email, ssoRefuseSubjectMismatch)
		return false
	}
	if err != nil {
		slog.Error("single sign-on identity check", "via", viaOf(r), "err", err, "user_id", u.ID)
		return false
	}
	if pinned {
		// That it was remembered, not what: the protocol needs no identifier of
		// somebody at another system.
		h.LogActivity(r, activity.Entry{
			UserID:     &u.ID,
			ActorEmail: u.Email,
			Action:     activity.ActionUserUpdate,
			EntityType: "user",
			EntityID:   u.ID,
			Metadata:   map[string]any{"field": "sso_subject", "via": viaOf(r)},
		})
		return true
	}
	// Renamed at the provider: worth one line, and nothing changes here. The
	// linked name is what forward authentication goes by.
	if linked, err := h.users.LinkedIdentity(r.Context(), u.ID); err == nil && linked != ident.Username {
		slog.Info("single sign-on: the identity has another username than the account is linked to",
			"via", viaOf(r), "user_id", u.ID, "linked", linked, "username", ident.Username)
	}
	return true
}

// syncRightsFromGroups re-derives what a person may do from the groups the
// identity provider vouched for, and returns the role the session is to carry.
//
// It runs on every sign-in and not once at account creation, which is the whole
// point: a demotion made in the directory has to take effect here at the
// next sign-in rather than at the next session expiry. auth.RequireAuth re-reads
// users.role from the database on every request, so a role written here is in
// force one request later.
//
// The returned error is a refused sign-in and never a server error. The caller
// turns it into refuseSSO plus a fall-through to the password form.
//
// Four traps live in this function and three of them pass a naive
// implementation's own tests. They are named at the places they bite.
func (h *Handler) syncRightsFromGroups(ctx context.Context, r *http.Request,
	u *user.User, ident *web.Identity) (string, error) {

	// Trap one, and the only one an ordinary test does not catch by accident.
	// ident.HasGroup compares whole elements of the pipe-separated header;
	// strings.Contains(rawHeader, "holzcloud-admins") — the obvious version — is
	// true for somebody whose only group is not-holzcloud-admins, and for
	// holzcloud-admins-x, and for anything with the name buried inside it.
	// internal/web/forwardauth.go wrote HasGroup for exactly this reason.
	//
	// Trap two is the empty configured group. strings.Split("", "|") is a slice
	// of one empty string, so a membership test against the naive result reports
	// that everybody is in the group named "" — splitGroups drops empty elements
	// and this condition refuses an empty configured name outright, because
	// HOLZCLOUD_SSO_ADMIN_GROUP has no default and an unset one must grant
	// administration to nobody rather than to everybody.
	//
	// And want is one of exactly two values. users.role carries a table-level
	// CHECK (role IN ('admin','editor')) at 00001:7; loosening a table-head
	// CHECK in SQLite means rebuilding a table with foreign-key children, so
	// there is no third role and this is not the place that invents one.
	want := user.RoleEditor
	if h.cfg.SSOAdminGroup != "" && ident.HasGroup(h.cfg.SSOAdminGroup) {
		want = user.RoleAdmin
	}

	// The last administrator is recognised before anything is written.
	//
	// user.Store.Update refuses to demote the last administrator and the case
	// below handles that refusal, but by then the website half would already
	// have run for an account that is going to stay an administrator — a write
	// nobody can see and a protocol row describing a change that did not
	// happen. Asking first keeps the lagging role exactly as it was. The
	// refusal in Update stays as the backstop for the race in between.
	if want == user.RoleEditor && u.Role == user.RoleAdmin {
		if n, err := h.countAdmins(ctx); err == nil && n <= 1 {
			slog.Warn("single sign-on cannot apply a demotion: this is the last administrator", "via", viaOf(r),
				"user_id", u.ID, "email", u.Email, "username", ident.Username,
				"role", u.Role, "requested_role", want)
			want = u.Role
		}
	}

	// The websites before the role, whenever the account is to be an editor.
	//
	// This function used to write the role first. An administrator has no rows
	// in user_websites by design, so a demotion left an editor with no
	// assignment until the website half ran — and when the website half then
	// refused for want of a website group, or failed on a website that had
	// been deleted, the account stayed that way, which before migration 00052
	// was an editor of every website. Limiting first closes the gap from the
	// side that fails safe: a limit on an account that is still an
	// administrator is invisible, because user.Store.Rights answers
	// Everything() for the role before it reads a row.
	var refusal error
	if want == user.RoleEditor {
		if err := h.syncWebsites(ctx, r, u, ident); err != nil {
			if !errors.Is(err, errSSONoWebsiteGroup) {
				return "", err
			}
			refusal = err
		}
	}

	if want != u.Role {
		err := h.users.Update(ctx, u.ID, u.Name, u.Email, want)
		switch {
		case errors.Is(err, user.ErrLastAdmin):
			// The identity provider asked for a demotion this installation
			// cannot perform. Locking the last administrator out because a group
			// changed on somebody else's server is a worse outcome than a role
			// that lags one sign-in behind, so the sign-in continues with the
			// role the account still has — loudly, because nothing else would
			// ever say so.
			slog.Warn("single sign-on cannot apply a demotion: this is the last administrator", "via", viaOf(r),
				"user_id", u.ID, "email", u.Email, "username", ident.Username,
				"role", u.Role, "requested_role", want)
			want = u.Role
		case err != nil:
			return "", fmt.Errorf("sync: set the role: %w", err)
		default:
			// One row per actual change, naming what it changed from and to.
			// The action is the existing one: entry.go says the names are the
			// filter contract and that a new name makes older rows unfindable
			// by a new filter, while metadata is free.
			h.LogActivity(r, activity.Entry{
				ActorEmail: u.Email,
				Action:     activity.ActionUserUpdate,
				EntityType: "user",
				EntityID:   u.ID,
				Metadata: map[string]any{
					"field": "role", "from": u.Role, "to": want, "via": viaOf(r),
				},
			})
		}
	}

	// An administrator signs in whatever the website half said, and the website
	// half does not run for one. An administrator's assignment is left exactly
	// as it is: user.Store.Rights returns Everything() for the role before it
	// reads user_websites, so anything written there would be invisible — and
	// an invisible write is a diff a later reader has to reason about for
	// nothing.
	if want == user.RoleAdmin {
		return want, nil
	}
	if refusal != nil {
		return "", refusal
	}
	return want, nil
}

// syncWebsites re-applies the website half of the rights for an account that
// is to be an editor. It returns errSSONoWebsiteGroup when the operator
// configured website groups and none of this person's groups is one of them;
// the caller turns that into a refused sign-in after the role is settled.
func (h *Handler) syncWebsites(ctx context.Context, r *http.Request, u *user.User, ident *web.Identity) error {
	// The website half only runs where the operator configured it, and the
	// distinction is not a convenience.
	//
	// With HOLZCLOUD_SSO_WEBSITE_GROUPS unset there is no mapping from a group
	// to a website, so "your groups match no configured website" is true of
	// everybody and says nothing about anybody. Refusing on it would lock every
	// editor out of single sign-on the moment group synchronisation shipped —
	// including the account provisioning had just created and correctly assigned
	// one line earlier — and it would do so silently, because a refusal here
	// looks exactly like the ordinary password form.
	//
	// Leaving the assignment alone is safe in the way that matters: the rule
	// this function must never break is that it does not *write* an empty
	// assignment, and writing nothing cannot. An account that already had no
	// rows keeps none and keeps whatever it could reach before; no SSO path
	// creates that state, because provisioning writes its one row in the same
	// function that creates the account.
	//
	// Once the operator has configured even one group=website pair they have
	// opted into group-driven website access, and from then on "no matching
	// group" is an answer rather than an absence of a question.
	if len(h.cfg.SSOWebsiteGroups) == 0 {
		return nil
	}

	// A group this installation has never heard of is ignored rather than
	// refused: a directory carries groups that have nothing to do with this
	// program, and that is normal.
	ids := make([]int64, 0, len(ident.Groups))
	seen := make(map[int64]bool, len(ident.Groups))
	for _, group := range ident.Groups {
		id, ok := h.cfg.SSOWebsiteGroups[group]
		if !ok || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	// SetRights sorts and deduplicates again; doing it here as well is what
	// makes the comparison against the stored assignment below reliable, since
	// user.Store.Rights returns its rows ORDER BY website_id.
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	current, err := h.users.Assignment(ctx, u.ID)
	if err != nil {
		return fmt.Errorf("sync: read the current rights: %w", err)
	}

	if len(ids) == 0 {
		// An empty assignment written for an account nobody limited is not
		// "no websites": NewWebsiteAccessLookup gives every website to an
		// account that is neither limited nor assigned, which is right for an
		// account created by hand — see internal/user/rights.go.
		//
		// Provisioning closes that road for account *creation*: a provisioned
		// account gets its one row in the same function that creates it. This
		// is the same door reached from the other side, because sync re-applies the
		// rights on every sign-in. An operator who removes somebody's last
		// website group at the identity provider means to take their access
		// away, and writing an empty list would hand them everything —
		// the same inversion arrived at by subtraction instead of by creation.
		//
		// So for an editor nothing is written and the sign-in is refused. The
		// existing rows survive untouched: a refusal that also emptied the
		// assignment would be this very bug wearing a different hat.
		//
		// An administrator being demoted is the same rule seen from the other
		// side. Their rows — none by design, or rows left over from before a
		// promotion — are about to become an editor's rows, and the identity
		// provider has just said this person has no website here. So the
		// account is limited to nothing before the role changes, and a demotion
		// that the role half then fails to write leaves an administrator with an
		// invisible limit rather than an editor with none.
		if u.Role == user.RoleAdmin {
			nothing := user.Nothing()
			nothing.MayPublish = current.MayPublish
			if err := h.users.SetRights(ctx, u.ID, nothing); err != nil {
				return fmt.Errorf("sync: limit a demoted administrator to no website: %w", err)
			}
			h.LogActivity(r, activity.Entry{
				ActorEmail: u.Email,
				Action:     activity.ActionUserUpdate,
				EntityType: "user",
				EntityID:   u.ID,
				Metadata: map[string]any{
					"field": "websites", "from": current.Websites, "to": []int64{},
					"limited": true, "via": viaOf(r),
				},
			})
		}
		return errSSONoWebsiteGroup
	}

	if !sameWebsites(current.Websites, ids) {
		// Trap four. MayPublish is read and carried through, never derived: no
		// group grants the publishing right, and an operator who decided that
		// somebody submits rather than publishes made that decision about a
		// person. A literal here would undo it on a schedule.
		if err := h.users.SetRights(ctx, u.ID,
			user.Rights{MayPublish: current.MayPublish, Websites: ids}); err != nil {
			return fmt.Errorf("sync: set the website assignment: %w", err)
		}
		// Only on a difference, and that is what keeps /admin/protokoll
		// readable: SetRights is idempotent, so calling it every time would be
		// harmless and logging every time would not.
		h.LogActivity(r, activity.Entry{
			ActorEmail: u.Email,
			Action:     activity.ActionUserUpdate,
			EntityType: "user",
			EntityID:   u.ID,
			Metadata: map[string]any{
				"field": "websites", "from": current.Websites, "to": ids, "via": viaOf(r),
			},
		})
	}

	return nil
}

// sameWebsites reports whether two sorted assignments are the same.
//
// Both sides arrive sorted — user.Store.Rights reads ORDER BY website_id and the
// caller sorts what it collected — so this is an element-wise comparison and not
// a set comparison, which is what makes an unchanged sign-in write nothing.
func sameWebsites(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// refreshSSOSession re-applies the rights of a running single sign-on session
// for the identity it was established for. It reports false when the session
// must end: the identity is no longer linked to this account, the rights are
// refused, or the database cannot say.
//
// A database that cannot answer ends the session rather than keeping rights
// nobody could re-check; the next request is an ordinary sign-in again.
func (h *Handler) refreshSSOSession(r *http.Request, uid int64, ident *web.Identity) bool {
	ctx := r.Context()
	u, err := h.users.GetBySSOUsername(ctx, ident.Username)
	if err != nil {
		slog.Error("single sign-on session refresh lookup", "via", viaOf(r), "err", err, "user_id", uid)
		return false
	}
	if u == nil || u.ID != uid {
		return false
	}
	role, err := h.syncRightsFromGroups(ctx, r, u, ident)
	if err != nil {
		reason := ssoRefuseSyncFailed
		if errors.Is(err, errSSONoWebsiteGroup) {
			reason = ssoRefuseNoWebsiteGroup
		}
		h.refuseSSO(r, ident, u.Email, reason)
		return false
	}
	if role != h.sm.GetString(ctx, auth.SessionKeyUserRole) {
		h.sm.Put(ctx, auth.SessionKeyUserRole, role)
	}
	return true
}

// endSSOSession ends a session single sign-on established, and says so in the
// protocol before the session forgets who it belonged to.
func (h *Handler) endSSOSession(r *http.Request, reason string) {
	uid := h.sm.GetInt64(r.Context(), auth.SessionKeyUserID)
	slog.Info("single sign-on ended a session", "via", viaOf(r), "user_id", uid, "reason", reason)
	h.LogActivity(r, activity.Entry{
		UserID:     &uid,
		Action:     activity.ActionAuthLogout,
		EntityType: "user",
		EntityID:   uid,
		// The reason is one of a handful of codes — sso_disabled,
		// rights_refused, identity_changed — and never "by_hand", which is what
		// the sign-out button writes. Between them the protocol can say whether
		// somebody left or was shown the door.
		Metadata: map[string]any{"via": viaOf(r), "reason": reason},
	})
	err := h.sm.Destroy(r.Context())
	if errors.Is(err, auth.ErrSessionEnded) {
		// A parallel request ended it first. Destroy stops there, before it
		// empties the session, and this request must not go on as the account.
		// The store does not write an ended session back.
		err = h.sm.Clear(r.Context())
	}
	if err != nil {
		slog.Error("single sign-on could not end a session", "via", viaOf(r), "err", err, "user_id", uid)
	}
}

// provisionSSOUser creates the account an identity names and gives it the one
// website it is allowed into, in that order and in the same request.
//
// # Nothing takes it away again
//
// Open on purpose. An account made here outlives the identity that
// made it: remove the person at the identity provider and the row stays, still
// carrying its rights, reachable by anybody who can set a password on it. That
// is not a hole a request can close — this code only ever hears about
// identities that ARRIVE, and an identity that has been deleted arrives never.
// Knowing it is gone means asking the directory, which means a client, a
// schedule and a credential, and a wrong answer from any of the three deletes
// somebody's account.
//
// Until that exists the honest shape is the one here: the account is visible
// under Users like any other, its origin is in the protocol
// (ActionUserCreate with via=sso), and an operator removes it the way they
// remove any account. deploy/DEPLOY.md says so where an operator reads it.
//
// It returns an error rather than writing anything to the response: every
// failure here is a refused sign-in that falls through to the password form,
// and none of them is a partially created account.
func (h *Handler) provisionSSOUser(r *http.Request, ident *web.Identity, email string) (*user.User, error) {
	ctx := r.Context()

	// The empty address is refused here as well as at step 4, and this is not
	// belt and braces.
	//
	// users.email is declared NOT NULL UNIQUE COLLATE NOCASE and nothing in
	// that declaration forbids the empty string, so an account row carrying one
	// is legal. A test proved what that means for the sign-in path: without its
	// guard an identity with no e-mail header is not refused but looked up, and
	// it matches such a row. Creating one here would mint exactly that account,
	// and the next identity arriving without an e-mail header would sign in as
	// it. The guard belongs to whichever function could create the row, which
	// is this one.
	if email == "" {
		return nil, errSSOEmptyAddress
	}

	// A value nobody will ever know, existing only so that users.password can
	// hold an Argon2id hash of something. 00001:6 declares password TEXT NOT
	// NULL with no CHECK, which is the whole reason this needs no migration.
	// It is not returned, not stored anywhere else, and not written to any log
	// at any level: nobody chose a password for this account, so nobody and
	// nothing may learn one.
	secret, err := randomSecret()
	if err != nil {
		return nil, fmt.Errorf("provision: %w", err)
	}

	// An editor, always.
	//
	// Which role a group grants is the group synchronisation's decision, made
	// again on every
	// sign-in so that a demotion at the identity provider takes effect here.
	// Creating an administrator would pre-empt that decision with the one role
	// NewWebsiteAccessLookup answers before it counts any assignment at all —
	// the first stranger through the door would skip the entire defence the
	// branch above describes.
	id, err := h.users.Create(ctx, ident.Name, email, secret, user.RoleEditor)
	if errors.Is(err, user.ErrDuplicateEmail) {
		// Two requests for one new identity is a race, not an error. The
		// database resolved it — users.email is UNIQUE COLLATE NOCASE — and the
		// honest answer is the row that won, but only if it won for this
		// identity. This branch used to return whatever account carried the
		// address, which was a second door to the same takeover. The winner
		// links its account
		// last, after the website assignment, so an account found here is
		// complete; one not found yet is a refused sign-in this time and a
		// sign-in on the next request.
		existing, readErr := h.users.GetBySSOUsername(ctx, ident.Username)
		if readErr != nil {
			return nil, fmt.Errorf("provision: re-read after a duplicate address: %w", readErr)
		}
		if existing == nil {
			return nil, errors.New("provision: the address belongs to an account not linked to this identity")
		}
		return existing, nil
	}
	if err != nil {
		return nil, fmt.Errorf("provision: create the account: %w", err)
	}

	// The line the plan exists for. MayPublish matches what a hand-created
	// editor gets by default; the single-element slice is what stops the count
	// above from being zero.
	rights := user.Rights{MayPublish: true, Websites: []int64{h.cfg.SSODefaultWebsite}}
	if err := h.users.SetRights(ctx, id, rights); err != nil {
		// The compensation, and it is not optional. An account that exists with
		// no assignment is precisely the state the branch above describes, so
		// leaving one behind after a failed second statement would create the
		// vulnerability by accident rather than by design. The ordinary delete
		// path is the compensation, as elsewhere in this codebase.
		if delErr := h.users.Delete(ctx, id); delErr != nil {
			// The one case an operator has to repair by hand, so the line names
			// the row: an account with no website assignment may enter every
			// website there is.
			slog.Error("single sign-on could not remove a half-provisioned account", "via", viaOf(r),
				"err", delErr, "user_id", id, "username", ident.Username)
		}
		return nil, fmt.Errorf("provision: assign the default website: %w", err)
	}

	// The link, last, and under the same compensation. Last because the link
	// is what makes the account findable by this identity: the race branch
	// above and step 5 of every later sign-in reach an account only through
	// it, so neither can hand out one that does not have its website yet. An
	// account created for an identity and not linked to it would be reachable
	// by nobody — harmless, and a row nobody can explain — so a failed link
	// removes the account like a failed assignment does.
	if err := h.users.LinkProvisioned(ctx, id, ident.Username); err != nil {
		if delErr := h.users.Delete(ctx, id); delErr != nil {
			slog.Error("single sign-on could not remove an unlinked provisioned account", "via", viaOf(r),
				"err", delErr, "user_id", id, "username", ident.Username)
		}
		return nil, fmt.Errorf("provision: link the identity: %w", err)
	}

	// An account came into existence without a person asking for one. That
	// belongs in the server log and in the protocol beside every hand-made
	// account, which is why the action is the ordinary one and only the
	// metadata says where it came from: entry.go's comment says the action
	// names are the filter contract and that a new one makes older rows
	// unfindable, while metadata is free.
	slog.Info("single sign-on provisioned an account", "via", viaOf(r),
		"user_id", id, "email", email, "website_id", h.cfg.SSODefaultWebsite,
		"username", ident.Username)
	// UserID is named here rather than left to LogActivity, and that is window
	// 22. LogActivity fills it from the session; at provisioning there is no
	// session yet, so the row went in with user_id NULL while every other row
	// of the same sign-in — the rights rows a moment later — carried the
	// account. One kind of row, findable through the protocol's user filter
	// sometimes and not others, which is the worst of the two.
	//
	// Whose id it is, is the same answer the rights rows already give: the row
	// is ABOUT this account, and the actor either way is the identity provider,
	// which has no account here to name.
	h.LogActivity(r, activity.Entry{
		UserID:     &id,
		ActorEmail: email,
		Action:     activity.ActionUserCreate,
		EntityType: "user",
		EntityID:   id,
		Metadata:   map[string]any{"via": viaOf(r)},
	})

	u, err := h.users.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("provision: read back the account: %w", err)
	}
	if u == nil {
		return nil, errors.New("provision: the account was created and cannot be read back")
	}
	return u, nil
}

// randomSecret returns 32 bytes from crypto/rand, base64 raw-URL encoded.
//
// 43 characters, comfortably above auth.MinPasswordLength, which
// user.Store.Create enforces. Its only purpose is to be hashed and forgotten in
// the same statement.
func randomSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("read random bytes: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// refuseSSO records a forward-auth sign-in that did not happen.
//
// One line in the server log naming the identity, the reason and the client
// address, and one row in the protocol carrying the attempted address — the
// same shape the password form's failure branch writes, and for the reason its
// comment gives: at a failed attempt there is no account, and the attempted
// address is the thing one wants to recognise later.
//
// It deliberately does not touch the login throttle. That limiter keys on an
// address plus an account and exists to slow password guessing; a forward-auth
// request carries no password to guess, and feeding it would let a stranger at
// the identity provider lock a real account out of the password form.
func (h *Handler) refuseSSO(r *http.Request, ident *web.Identity, email, reason string) {
	var ip string
	if h.clientIP != nil {
		ip = h.clientIP.ClientIP(r)
	}
	// The server log keeps every refusal. It is a file that rotates, and an
	// operator reading it is reading it now.
	slog.Warn("single sign-on sign-in refused", "via", viaOf(r),
		"username", ident.Username, "reason", reason, "ip", ip)

	// The protocol keeps one per identity per quarter of an hour, and this is
	// why.
	//
	// A refused identity is refused on EVERY request, because nothing about the
	// request changes: the proxy asserts the same person, the same rule turns
	// them away, and the next page they click does it again. One row each meant
	// a proxy stuck on a denied identity could grow activity_log without bound
	// — a page view is not an attempt, and the protocol is a database table
	// that nothing prunes.
	//
	// The obvious cure is barred on purpose: this path must not
	// feed the sign-in brake, because a proxy asserting a wrong identity would
	// then lock out the person whose address it names. So the brake is on the
	// WRITING and not on the refusing. Every request is still refused, still
	// logged to the file, and still costs the visitor nothing but a password
	// form.
	//
	// The reason travels with it. Until now it went only to the file, so the
	// protocol said "somebody was turned away" and could not say why — window
	// 28's first half. The action stays the existing one: entry.go says the
	// action names are the filter contract and a new name makes older rows
	// unfindable, while metadata is free.
	if !h.refusalWorthRecording(ident.Username, reason) {
		return
	}
	h.LogActivity(r, activity.Entry{
		ActorEmail: email,
		Action:     activity.ActionAuthLoginFail,
		EntityType: "user",
		Metadata:   map[string]any{"via": viaOf(r), "reason": reason},
	})
}

// refusalInterval is how often one refused identity may write a protocol row.
//
// Long enough that a proxy in a loop writes four rows an hour rather than one
// per page view; short enough that somebody watching the screen while they
// debug a misconfigured group sees their own attempt appear.
const refusalInterval = 15 * time.Minute

// maxRefusalsTracked bounds the memory this brake costs.
//
// The key is the identity the PROXY asserted, so a broken or hostile proxy can
// mint them at will; without a bound the brake against an unbounded table would
// be an unbounded map. At the cap the table is emptied rather than evicted one
// by one: the worst that costs is a second row for an identity that was already
// recorded, which is the safe direction — a refusal is never lost, only
// occasionally repeated.
const maxRefusalsTracked = 1024

// refusalWorthRecording reports whether this refusal should reach the protocol,
// and remembers that it did.
//
// In memory and not in the database. It is a limit on writing rather than a
// security decision: after a restart the first refusal of each identity is
// written again, which is one extra row and exactly what a reader would want.
func (h *Handler) refusalWorthRecording(username, reason string) bool {
	key := username + "\x00" + reason
	now := time.Now()

	h.refusalMu.Lock()
	defer h.refusalMu.Unlock()
	if h.refusalSeen == nil {
		h.refusalSeen = make(map[string]time.Time)
	}
	if last, ok := h.refusalSeen[key]; ok && now.Sub(last) < refusalInterval {
		return false
	}
	if len(h.refusalSeen) >= maxRefusalsTracked {
		h.refusalSeen = make(map[string]time.Time)
	}
	h.refusalSeen[key] = now
	return true
}

// isASCII reports whether every byte of s is below 0x80.
//
// The whole of the case-folding trap above rests on this one line: within ASCII
// the database's NOCASE and Go's ToLower agree about which addresses are the
// same account, and outside it they do not.
func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}
