// SPDX-FileCopyrightText: 2027 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package plugin

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// migrationSums says which checksums stand for one migration's SQL. current is
// what gets recorded: the statements without whole-line comments and blank
// lines, so that editing a comment is not a changed migration. accepted holds
// every form a row may already carry, the two older ones being the file as it
// is and the file without the licence header that was added to it later.
func migrationSums(query string) (current string, accepted map[string]bool) {
	current = sumOf(withoutCommentLines(query))
	accepted = map[string]bool{current: true, sumOf(query): true, sumOf(withoutLicenceHeader(query)): true}
	return current, accepted
}

func sumOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// withoutLicenceHeader drops leading "-- SPDX-" lines and the blank line after.
func withoutLicenceHeader(query string) string {
	rest, found := query, false
	for strings.HasPrefix(rest, "-- SPDX-") {
		_, rest, _ = strings.Cut(rest, "\n")
		found = true
	}
	if !found {
		return query
	}
	return strings.TrimPrefix(rest, "\n")
}

// withoutCommentLines drops the lines that are blank or only a "--" comment. A
// line that starts inside a string, a quoted name or a block comment is kept
// as it is, because there it is content.
func withoutCommentLines(query string) string {
	var out strings.Builder
	var open byte // ', ", `, ] or * while one is open
	for _, line := range strings.SplitAfter(query, "\n") {
		if open == 0 {
			t := strings.TrimSpace(line)
			if t == "" || strings.HasPrefix(t, "--") {
				continue
			}
		}
		out.WriteString(line)
		open = openAfter(line, open)
	}
	return out.String()
}

func openAfter(line string, open byte) byte {
	for i := 0; i < len(line); i++ {
		c := line[i]
		next := byte(0)
		if i+1 < len(line) {
			next = line[i+1]
		}
		switch {
		case open == '*':
			if c == '*' && next == '/' {
				open, i = 0, i+1
			}
		case open != 0:
			if c == open {
				open = 0
			}
		case c == '-' && next == '-':
			return 0
		case c == '/' && next == '*':
			open, i = '*', i+1
		case c == '\'' || c == '"' || c == '`':
			open = c
		case c == '[':
			open = ']'
		}
	}
	return open
}
