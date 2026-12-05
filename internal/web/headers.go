// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"net/http"
	"strings"
)

// adminCSP locks the admin UI down to same-origin resources.
//
// script-src is 'self' only — the admin templates contain no inline scripts, so
// an injected <script> cannot execute even if some field escapes escaping.
// style-src needs 'unsafe-inline' because the templates use style="..."
// attributes; inline styles are not an execution vector.
const adminCSP = "default-src 'self'; " +
	"script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; " +
	"font-src 'self'; " +
	"connect-src 'self'; " +
	"form-action 'self'; " +
	"frame-ancestors 'none'; " +
	"base-uri 'none'; " +
	"object-src 'none'"

// publicCSP applies to the public site.
//
// Nothing may be loaded from a third party at runtime, so the
// public site is confined to its own origin exactly like the admin UI. It is
// slightly looser in two places: user templates may carry style attributes, and
// same-origin framing is allowed so a site can embed its own pages.
const publicCSP = publicCSPPrefix + "form-action 'self'; " + publicCSPSuffix

const publicCSPPrefix = "default-src 'self'; " +
	"script-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; " +
	"font-src 'self'; " +
	"connect-src 'self'; "

const publicCSPSuffix = "frame-ancestors 'self'; " +
	"base-uri 'self'; " +
	"object-src 'none'"

// PaymentFormAction is the origin a checkout may hand the customer over to.
//
// This is not a hole in "nothing loads at runtime". Nothing is loaded: the
// customer navigates away to pay and comes back, which is the outbound-link
// case the rule leaves open, and it is the whole reason card details never
// touch this server.
//
// It has to be in form-action because the checkout answers its own POST with a
// redirect to the provider, and a redirect after a form submission is checked
// against form-action by some browsers — Safari among them. Without this the
// TWINT payment on an iPhone dies silently at the moment of the handover, and
// nothing in the server log says why.
const PaymentFormAction = "https://*.payrexx.com"

// PublicCSP builds the public policy.
//
// extraFormAction is empty on an installation that takes no online payments,
// which leaves the policy exactly as strict as it was before payments existed.
func PublicCSP(extraFormAction ...string) string {
	action := "form-action 'self'"
	for _, origin := range extraFormAction {
		if origin != "" {
			action += " " + origin
		}
	}
	return publicCSPPrefix + action + "; " + publicCSPSuffix
}

// SecureHeaders sets the response headers that apply to every route, including
// the public Content-Security-Policy.
//
// It runs outermost, so a handler further in can tighten the policy for its own
// response: AdminHeaders swaps in the stricter admin policy, and media
// responses swap in a sandbox policy for SVG and PDF.
func SecureHeaders(next http.Handler) http.Handler {
	return SecureHeadersWith(publicCSP)(next)
}

// SecureHeadersWith is SecureHeaders with a policy chosen at startup, so an
// installation that takes online payments can allow the handover to the
// provider and one that does not stays as tight as it always was.
func SecureHeadersWith(csp string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Content-Security-Policy", csp)
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "same-origin")
			h.Set("Cross-Origin-Opener-Policy", "same-origin")
			next.ServeHTTP(w, r)
		})
	}
}

// AdminHeaders adds the strict admin Content-Security-Policy and clickjacking
// protection on top of SecureHeaders.
func AdminHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", adminCSP)
		h.Set("X-Frame-Options", "DENY")
		// Admin responses are per-user; never let a shared cache keep them.
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// AllowSameOriginFrame lets this one response be shown inside a frame of the
// admin itself — the design screen shows the website beside its settings. Only
// the admin's own origin may frame it; every other admin response keeps
// frame-ancestors 'none'.
func AllowSameOriginFrame(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", strings.Replace(adminCSP, "frame-ancestors 'none'", "frame-ancestors 'self'", 1))
	h.Set("X-Frame-Options", "SAMEORIGIN")
}

// AllowFormActionTo lets the form on this one response be answered with a
// redirect to origin. The OAuth consent page needs it: agreeing sends the
// browser back to the assistant that asked, and browsers check a redirect
// after a form submission against form-action — without this the operator
// presses "Connect" and nothing visible happens.
//
// Only the one origin, only on the one page, and only an origin the client
// registered beforehand.
func AllowFormActionTo(w http.ResponseWriter, origin string) {
	if origin == "" || strings.ContainsAny(origin, " ;,'\"") {
		return
	}
	h := w.Header()
	h.Set("Content-Security-Policy", strings.Replace(h.Get("Content-Security-Policy"),
		"form-action 'self'", "form-action 'self' "+origin, 1))
}

// AllowOpener keeps the window that opened this page able to hear back from
// it. An assistant's web app opens its sign-in in a new window and waits for
// that window to come back; Cross-Origin-Opener-Policy: same-origin cuts the
// connection the moment a page with it is shown, and the app then waits
// forever. Set on the pages of the OAuth sign-in and nowhere else.
func AllowOpener(w http.ResponseWriter) {
	w.Header().Set("Cross-Origin-Opener-Policy", "unsafe-none")
}

// ForbidScript makes this response one on which no script runs.
//
// A plugin's answer is the one public response that never needs script: a form
// posts and a link navigates without it, and the plugin's own code runs in the
// host, not in the browser. A plugin page that carried an inline script, an
// event handler or a javascript: URL would otherwise run it on the origin of
// the website, which shares a session with the admin, so script-src is set to
// 'none' whatever the response said before.
//
// The policy the response already carries is rewritten, not replaced, so it
// composes with AllowFormActionTo and the payment form-action: every other
// directive stays as it was. A response without a policy starts from the public
// one. The element and attribute forms of the directive are closed as well,
// because they would otherwise take precedence over script-src for the
// browsers that know them.
func ForbidScript(w http.ResponseWriter) {
	h := w.Header()
	csp := h.Get("Content-Security-Policy")
	if strings.TrimSpace(csp) == "" {
		csp = publicCSP
	}
	var out []string
	seen := false
	for _, d := range strings.Split(csp, ";") {
		d = strings.TrimSpace(d)
		if d == "" {
			continue
		}
		name, _, _ := strings.Cut(d, " ")
		switch strings.ToLower(name) {
		case "script-src":
			seen = true
			out = append(out, "script-src 'none'")
		case "script-src-elem", "script-src-attr":
			out = append(out, strings.ToLower(name)+" 'none'")
		default:
			out = append(out, d)
		}
	}
	if !seen {
		out = append(out, "script-src 'none'")
	}
	h.Set("Content-Security-Policy", strings.Join(out, "; "))
	h.Set("X-Content-Type-Options", "nosniff")
}
