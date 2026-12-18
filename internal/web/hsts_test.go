// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHSTSWritesExactlyOneValueOnEveryStatus(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotFound, http.StatusInternalServerError} {
		h := HSTS(600)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
		}))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		got := rec.Header().Values("Strict-Transport-Security")
		if len(got) != 1 || got[0] != "max-age=600" {
			t.Errorf("status %d: Strict-Transport-Security %q, want [max-age=600]", status, got)
		}
	}
}

func TestHSTSReplacesAnEarlierValue(t *testing.T) {
	h := HSTS(600)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	rec := httptest.NewRecorder()
	rec.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	got := rec.Header().Values("Strict-Transport-Security")
	if len(got) != 1 || got[0] != "max-age=600" {
		t.Errorf("Strict-Transport-Security %q, want the earlier value replaced by [max-age=600]", got)
	}
}
