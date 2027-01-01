// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package web

import "strings"

// secretPathMarkers are the addresses whose next part is itself the permission:
// whoever reads it can do what the link was made for.
//
// A new route that carries a secret is added here. The route test in
// cmd/holzcloud reads every {token} route registered there and fails until it
// is.
var secretPathMarkers = []string{
	"/admin/activate/",
	"/admin/reset/",
	"/ai/upload/",
	"/vorschau/",
	"/bestellung/",
	"/zahlung/zurueck/",
}

// redactedSecret stands where the secret of a link was.
const redactedSecret = "[redacted]"

// LogPath is an address as it may be written down: everything after the first
// marker of a one-time link is replaced.
//
// The marker is looked for anywhere and not only at the start, which covers a
// language prefix in front of it and a whole address as a Referer carries it.
// Use it for what is logged or reported, never for the request itself.
func LogPath(address string) string {
	lower := lowerASCII(address)
	cut := -1
	for _, marker := range secretPathMarkers {
		if i := strings.Index(lower, marker); i >= 0 {
			if end := i + len(marker); cut < 0 || end < cut {
				cut = end
			}
		}
	}
	if cut < 0 || cut == len(address) {
		return address
	}
	return address[:cut] + redactedSecret
}

// lowerASCII folds A to Z and nothing else, so that a position in the result is
// the same position in the input. strings.ToLower changes the length of some
// non-ASCII characters.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}
