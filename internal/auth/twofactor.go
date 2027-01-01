// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/alexedwards/scs/v2"
)

// SessionKeyPendingUserID holds the account that passed the password check but
// has not yet presented a code.
//
// A separate key rather than user_id with a flag beside it: everything that
// grants access reads user_id, so a half-authenticated session that set it
// would be a session that is signed in until some other check happens to
// notice. Here the session simply has no user until the second factor is done.
const SessionKeyPendingUserID = "pending_user_id"

// SessionKeyPendingNonce holds a random value minted for each pending sign-in.
// The wrong codes of that sign-in are counted under it on the server (see
// LoginThrottle.PendingSignIn), not in the session: a count kept in the
// session is read and written back by every request, so codes sent in
// parallel all read the same number and none of them ended the sign-in
// A new password sign-in mints a new nonce, and with it a fresh
// count, whichever account it is for.
const SessionKeyPendingNonce = "pending_nonce"

// PendingSecondFactorFailures is how many wrong codes end a pending sign-in:
// the visitor is sent back to the password. It holds under parallel requests,
// because each code reserves its place in the count before it is looked at.
//
// It is a reset for the person at the keyboard, not the bound on guessing:
// typing the right password again costs no login attempt (a right password
// clears the account's login key) and starts a new pending sign-in with three
// more. The bound is SecondFactorAccountMax per account in a window, which a
// visitor who starts over cannot get around.
const PendingSecondFactorFailures = 3

// PendingSignInWindow is how long the wrong codes of one pending sign-in are
// remembered: as long as the session that carries it can live (SessionLifetime),
// so a pending sign-in that has ended cannot come back with a fresh count. It
// is not a deadline for the sign-in itself; the session's own timeouts are.
const PendingSignInWindow = SessionLifetime

// BeginPendingSignIn marks the session as having passed the password of id,
// with a fresh nonce for counting its wrong codes.
func BeginPendingSignIn(ctx context.Context, sm *scs.SessionManager, id int64) error {
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return fmt.Errorf("pending sign-in nonce: %w", err)
	}
	sm.Put(ctx, SessionKeyPendingUserID, id)
	sm.Put(ctx, SessionKeyPendingNonce, hex.EncodeToString(nonce))
	return nil
}

// EndPendingSignIn takes the pending sign-in out of the session, whichever way
// it ended.
func EndPendingSignIn(ctx context.Context, sm *scs.SessionManager) {
	sm.Remove(ctx, SessionKeyPendingUserID)
	sm.Remove(ctx, SessionKeyPendingNonce)
}

// SetupPath is where an account that must set up two-factor is sent.
const SetupPath = "/admin/2fa/einrichten"

// VerifyPath is where a half-authenticated session is sent.
const VerifyPath = "/admin/2fa"

// SecondFactorState is what the enforcement middleware needs to know about an
// account.
type SecondFactorState struct {
	Role string
	// Enabled is true once the account has confirmed an authenticator.
	Enabled bool
}

// SecondFactorLookup reads an account's two-factor state.
type SecondFactorLookup func(ctx context.Context, id int64) (SecondFactorState, error)

// MustHaveSecondFactor decides who is required to set one up.
//
// Administrators are, because an administrator can change every password on the
// installation, upload a template and reach every site. Editors are not: they
// can be given the choice, and forcing a second factor on someone who edits
// opening hours is how shared logins get created.
//
// viaSSO is how the session was established, not who established it. A session
// that came through the reverse proxy has already passed whatever the identity
// provider demanded of it, so asking for a second factor here would ask the
// same person for two — and the developer decided on 2026-09-03 that it does
// not. The consequence belongs in the same breath as the decision: from that
// point on, whether an administrator of this installation is protected by two
// factors is settled on the operator's identity provider and not here. That
// dependency is not left in this comment. It is stated in DEPLOY.md and shown
// on two admin screens — the person's own account screen and the user list —
// so anybody changing this function knows what else has to change with it.
//
// This is the only home of the decision. Every screen that says "compulsory"
// and the middleware that enforces it ask this one function; there is no
// second predicate and no wrapper, which is why the parameter was added rather
// than a variant, so that the compiler enumerates the callers.
func MustHaveSecondFactor(role string, viaSSO bool) bool {
	return role == "admin" && !viaSSO
}

// RequireSecondFactor sends an account that owes a second factor to the setup
// page, and lets everything else through.
//
// It sits inside RequireAuth, so by the time it runs the session has a user.
func RequireSecondFactor(sm *scs.SessionManager, lookup SecondFactorLookup, ssoEnabled, oidcEnabled bool) Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if lookup == nil || isSecondFactorPath(r.URL.Path) {
				next.ServeHTTP(w, r)
				return
			}

			userID := sm.GetInt64(r.Context(), SessionKeyUserID)
			if userID == 0 {
				next.ServeHTTP(w, r)
				return
			}

			state, err := lookup(r.Context(), userID)
			if err != nil {
				slog.Error("second factor lookup failed", "err", err, "user_id", userID)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError)
				return
			}
			// scs answers false for a key that is not there, so a session
			// reached by password takes no new branch here at all. The switch
			// is part of the question: with single sign-on off, a mark that
			// outlived it exempts nobody.
			// Either way in through the identity provider, each asked together
			// with its own switch — a mark that outlives its switch must not
			// keep its exemption.
			viaSSO := (ssoEnabled && sm.GetBool(r.Context(), SessionKeyViaSSO)) ||
				(oidcEnabled && sm.GetBool(r.Context(), SessionKeyViaOIDC))
			if MustHaveSecondFactor(state.Role, viaSSO) && !state.Enabled {
				http.Redirect(w, r, SetupPath, http.StatusSeeOther)
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// isSecondFactorPath reports whether a path must stay reachable while an
// account still owes its second factor.
//
// Signing out has to work too: an account that cannot finish the setup and
// cannot leave is an account stuck on one screen. So does the confirmation
// screen, exactly it and nothing below it: the setup screen asks for the
// password and sends people there, and from there back again.
func isSecondFactorPath(path string) bool {
	return strings.HasPrefix(path, "/admin/2fa") || path == "/admin/logout" || path == ConfirmPath
}
