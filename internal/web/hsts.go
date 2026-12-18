// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"net/http"
	"strconv"
)

// HSTS returns middleware that tells browsers to stay on HTTPS for maxAge
// seconds. The value carries neither includeSubDomains nor preload: the
// application cannot know which subdomains the owner serves over HTTPS, and a
// preload entry cannot be taken back.
//
// The header is written with Set, so an earlier value is replaced and never
// doubled. Put it outermost, so that every answer carries it.
func HSTS(maxAge int64) func(http.Handler) http.Handler {
	value := "max-age=" + strconv.FormatInt(maxAge, 10)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Strict-Transport-Security", value)
			next.ServeHTTP(w, r)
		})
	}
}
