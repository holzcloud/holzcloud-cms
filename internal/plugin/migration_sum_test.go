// SPDX-FileCopyrightText: 2027 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package plugin

import "testing"

func TestACommentChangeIsNotAChangedMigration(t *testing.T) {
	const old = "-- Takes the messages over.\nSELECT 1;\n"
	const now = "-- SPDX-FileCopyrightText: 2026 holzcloud.ch\n-- SPDX-License-Identifier: AGPL-3.0-only\n\n" + old

	// A row written before the licence header was added holds the sum of old.
	if _, accepted := migrationSums(now); !accepted[sumOf(old)] {
		t.Error("the sum recorded before the header is no longer recognised")
	}
	a, _ := migrationSums(old)
	b, _ := migrationSums("-- another comment\n\n" + old)
	if a != b {
		t.Error("a comment line changes the recorded sum")
	}
	c, accepted := migrationSums("SELECT 2;\n")
	if a == c || accepted[sumOf(old)] {
		t.Error("a changed statement is not noticed")
	}
	x, _ := migrationSums("SELECT '\n-- one';\n")
	y, _ := migrationSums("SELECT '\n-- two';\n")
	if x == y {
		t.Error("a line inside a string counts as a comment")
	}
}
