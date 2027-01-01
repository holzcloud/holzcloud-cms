// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package web

import "testing"

func TestLogPathRemovesTheSecretOfALink(t *testing.T) {
	for in, want := range map[string]string{
		"/admin/reset/S3cret":          "/admin/reset/[redacted]",
		"/admin/activate/S3cret":       "/admin/activate/[redacted]",
		"/ai/upload/S3cret":            "/ai/upload/[redacted]",
		"/vorschau/S3cret":             "/vorschau/[redacted]",
		"/bestellung/S3cret":           "/bestellung/[redacted]",
		"/zahlung/zurueck/S3cret":      "/zahlung/zurueck/[redacted]",
		"/fr/bestellung/S3cret":        "/fr/bestellung/[redacted]",
		"/BESTELLUNG/S3cret":           "/BESTELLUNG/[redacted]",
		"/vorschau/S3cret/extra":       "/vorschau/[redacted]",
		"/İİ/vorschau/S3cret":          "/İİ/vorschau/[redacted]",
		"/vorschau//bestellung/S3cret": "/vorschau/[redacted]",

		"https://demo.test/vorschau/S3cret?x=1": "https://demo.test/vorschau/[redacted]",

		"/":            "/",
		"":             "",
		"/vorschau":    "/vorschau",
		"/bestellung/": "/bestellung/",
		"/admin/websites/1/bestellungen/2027-0001": "/admin/websites/1/bestellungen/2027-0001",
		"/hofladen/brot": "/hofladen/brot",
	} {
		if got := LogPath(in); got != want {
			t.Errorf("LogPath(%q) = %q, want %q", in, got, want)
		}
	}
}
