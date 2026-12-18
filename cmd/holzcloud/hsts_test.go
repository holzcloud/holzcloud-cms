// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// hstsValues asks the router and returns every Strict-Transport-Security
// value of the answer.
func hstsValues(h http.Handler, target, host string) []string {
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = host
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Header().Values("Strict-Transport-Security")
}

// hstsProbes are answers of four different layers: the health probe, the admin
// login, the website resolver on an unknown host and the admin host gate's own
// 404 on a website host.
var hstsProbes = []struct{ name, target, host string }{
	{"the liveness probe", "/healthz", "site.test"},
	{"the admin login", "/admin/login", "admin.test"},
	{"an unknown host", "/", "nobody.test"},
	{"the admin gate's 404", "/admin/login", "site.test"},
}

func TestHSTSOnlyBehindTLS(t *testing.T) {
	cases := []struct {
		name   string
		tweaks routerTweaks
		want   bool
	}{
		{"secure with a max age", routerTweaks{secure: true, hstsMaxAge: 604800}, true},
		{"not secure, with a max age", routerTweaks{secure: false, hstsMaxAge: 604800}, false},
		{"secure, max age 0", routerTweaks{secure: true, hstsMaxAge: 0}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tw := tc.tweaks
			tw.adminHost = "admin.test"
			tw.seed = hostSeed("", true)
			h, _, _ := testRouterWith(t, tw)
			for _, p := range hstsProbes {
				got := hstsValues(h, p.target, p.host)
				if !tc.want {
					if len(got) != 0 {
						t.Errorf("%s: Strict-Transport-Security %q, want none", p.name, got)
					}
					continue
				}
				if len(got) != 1 || got[0] != "max-age=604800" {
					t.Errorf("%s: Strict-Transport-Security %q, want exactly [max-age=604800]", p.name, got)
					continue
				}
				if strings.Contains(got[0], "includeSubDomains") || strings.Contains(got[0], "preload") {
					t.Errorf("%s: %q carries a directive the application must never send", p.name, got[0])
				}
			}
		})
	}
}
