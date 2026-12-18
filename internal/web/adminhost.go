// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
)

// adminPrefix reports whether p, an already normalised path, belongs to the
// administration: the admin, the OAuth endpoints and their well-known
// documents, the AI address and the upload links. The bare "/oauth" is left
// out: no route owns it, and a published page may use it as its slug.
//
// The "/ai/upload" literal mirrors ai.UploadPath. web must not import ai, so a
// test in cmd/holzcloud holds the two equal.
func adminPrefix(p string) bool {
	switch {
	case p == "/admin", strings.HasPrefix(p, "/admin/"),
		strings.HasPrefix(p, "/oauth/"),
		strings.HasPrefix(p, "/.well-known/oauth-"),
		p == "/ai",
		p == "/ai/upload", strings.HasPrefix(p, "/ai/upload/"):
		return true
	}
	return false
}

// AdminPath reports whether p belongs to the administration's host. It is the
// one prefix list: it classifies route patterns and plain paths. A request is
// asked about with AdminRequest, which looks at two views of its path.
func AdminPath(p string) bool {
	return adminPrefix(path.Clean("/" + p))
}

// AdminRequest reports whether the request is for the administration. It is
// true when either of two views of the path is an admin path.
//
// The decoded view is the path cleaned. It catches "//admin/login",
// "/x/../admin/" and "/ai/upload", which ServeMux answers with a redirect to
// the clean form (and a redirect on a website host would be a leak), and
// "/%61dmin/".
//
// The mux's view is what ServeMux matches: the escaped path cleaned, then each
// segment unescaped on its own. An escaped slash keeps dots inside one segment,
// so "/admin/reset/..%2F..%2F.." is the reset route with the token "../..", while
// its decoded path cleans to "/". That view is deliberately not cleaned a
// second time: a second Clean would fold the unescaped dots away and reopen the
// hole.
func AdminRequest(r *http.Request) bool {
	if adminPrefix(path.Clean("/" + r.URL.Path)) {
		return true
	}
	segs := strings.Split(path.Clean("/"+r.URL.EscapedPath()), "/")
	for i, s := range segs {
		if u, err := url.PathUnescape(s); err == nil {
			segs[i] = u
		}
	}
	return adminPrefix(strings.Join(segs, "/"))
}

// maxRefusedHosts bounds the set of hosts whose refusal was logged, and
// maxHostLog bounds each remembered host: the Host header is chosen by whoever
// sends the request, and an unbounded set would be a memory leak.
const (
	maxRefusedHosts = 32
	maxHostLog      = 253
)

// AdminHostGate answers a plain 404 for every admin path on any host but
// adminHost, for every method, with no redirect and no hint. It sits inside the
// security headers, so the 404 carries them, and outside the session layer, so
// a refused request neither loads nor writes a session.
//
// With adminHost empty it returns the handler unchanged. When the admin host is
// no website's domain (isSiteHost says so), a GET or HEAD of "/" there leads to
// "/admin/". A lookup error never locks anybody out: the request goes on.
func AdminHostGate(adminHost string, isSiteHost func(context.Context, string) (bool, error)) func(http.Handler) http.Handler {
	var (
		mu   sync.Mutex
		seen = map[string]struct{}{}
	)
	logRefusal := func(host string) {
		if len(host) > maxHostLog {
			host = host[:maxHostLog]
		}
		mu.Lock()
		_, known := seen[host]
		remember := !known && len(seen) < maxRefusedHosts
		if remember {
			seen[host] = struct{}{}
		}
		mu.Unlock()
		if remember {
			slog.Warn("administration request refused: this host is not the admin host",
				"setting", "HOLZCLOUD_ADMIN_HOST", "admin_host", adminHost, "asking_host", host)
		}
	}
	return func(next http.Handler) http.Handler {
		if adminHost == "" {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			host := domain.RequestHost(r)
			if host != adminHost {
				if AdminRequest(r) {
					logRefusal(host)
					http.NotFound(w, r)
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			if r.URL.Path == "/" && (r.Method == http.MethodGet || r.Method == http.MethodHead) && isSiteHost != nil {
				if site, err := isSiteHost(r.Context(), host); err == nil && !site {
					http.Redirect(w, r, "/admin/", http.StatusSeeOther)
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
