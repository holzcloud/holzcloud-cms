// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/ai"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// A link that carries its own permission must not lie in the journal, whichever
// way the server answers it.
func TestLogSecretsStayOutOfTheRequestLog(t *testing.T) {
	const secret = "S3cretOfTheLink"
	sink := &logSink{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(sink, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	handler, _, _ := testRouterWith(t, routerTweaks{shop: true, mcp: true, seed: hostSeed("", true)})

	for _, tc := range []struct{ target, logged string }{
		{"/admin/reset/", "/admin/reset/[redacted]"},
		{"/admin/activate/", "/admin/activate/[redacted]"},
		{"/ai/upload/", "/ai/upload/[redacted]"},
		{"/vorschau/", "/vorschau/[redacted]"},
		{"/bestellung/", "/bestellung/[redacted]"},
		{"/zahlung/zurueck/", "/zahlung/zurueck/[redacted]"},
		{"/fr/bestellung/", "/fr/bestellung/[redacted]"},
	} {
		before := len(sink.String())
		req := httptest.NewRequest(http.MethodGet, tc.target+secret, nil)
		req.Host = "site.test"
		handler.ServeHTTP(httptest.NewRecorder(), req)

		written := sink.String()[before:]
		if !strings.Contains(written, "msg=request") || !strings.Contains(written, "path="+tc.logged) {
			t.Errorf("GET %s<secret>: no request record for %s; log: %q", tc.target, tc.logged, written)
		}
	}
	if out := sink.String(); strings.Contains(out, secret) {
		t.Errorf("the log holds the secret of a link: %q", out)
	}
}

// Every route with a {token} is either redacted by web.LogPath or named here as
// one whose token opens nothing by itself.
func TestLogPathCoversEveryTokenRoute(t *testing.T) {
	src, err := os.ReadFile("main.go")
	if err != nil {
		t.Fatal(err)
	}
	quoted := regexp.MustCompile(`"(?:[A-Z]+ )?(/[^"\n]*\{token\}[^"\n]*)"`)
	routes := map[string]bool{}
	for _, m := range quoted.FindAllStringSubmatch(string(src), -1) {
		routes[m[1]] = true
	}
	if len(routes) < 8 {
		t.Fatalf("found %d routes with a {token} in main.go, want at least 8: %v", len(routes), routes)
	}

	const secret = "S3cretOfTheLink"
	addresses := []string{ai.UploadPath + secret}
	for route := range routes {
		// The token of a CSV import opens nothing by itself: the screens are for
		// signed-in administrators only, and internal/csvimport binds the upload
		// to the account that made it. It stays readable, so an operator can
		// follow one import through the log.
		if strings.HasPrefix(route, "/admin/csv-import/") {
			continue
		}
		addresses = append(addresses, strings.Replace(route, "{token}", secret, 1))
	}
	for _, address := range addresses {
		if got := web.LogPath(address); strings.Contains(got, secret) {
			t.Errorf("web.LogPath(%q) = %q keeps the secret; add the address to its markers", address, got)
		}
	}
}

// No log line writes a request address as it came in.
func TestLogSecretsNoSourceLogsARawAddress(t *testing.T) {
	address := regexp.MustCompile(`r\.URL\.Path\b|r\.URL\.String\(\)|r\.URL\.RequestURI\(\)|r\.URL\.EscapedPath\(\)|r\.RequestURI\b|r\.Referer\(\)`)
	logging := regexp.MustCompile(`\bslog\.|[lL]og(ger)?\.(Debug|Info|Warn|Error)|"(path|url|uri|from|referer)"\s*[,:)]`)

	checked := 0
	for _, root := range []string{"../../internal", "."} {
		err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				return err
			}
			src, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			checked++
			for n, line := range strings.Split(string(src), "\n") {
				if address.MatchString(line) && logging.MatchString(line) && !strings.Contains(line, "LogPath(") {
					t.Errorf("%s, line %d, writes a request address without web.LogPath: %s", file, n+1, strings.TrimSpace(line))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked < 100 {
		t.Fatalf("only %d source files were checked; the walk is looking in the wrong place", checked)
	}
}
