// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package textdiff_test

import (
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/textdiff"
)

func render(lines []textdiff.Line) string {
	var b strings.Builder
	for _, l := range lines {
		switch l.Kind {
		case textdiff.KindAdd:
			b.WriteString("+" + l.Text + "\n")
		case textdiff.KindDelete:
			b.WriteString("-" + l.Text + "\n")
		case textdiff.KindContext:
			b.WriteString(" " + l.Text + "\n")
		case textdiff.KindSkip:
			b.WriteString("…\n")
		}
	}
	return b.String()
}

func TestIdenticalTextsHaveNoChangedLines(t *testing.T) {
	lines := textdiff.Lines("eins\nzwei\ndrei\n", "eins\nzwei\ndrei\n")
	for _, l := range lines {
		if l.Kind != textdiff.KindContext {
			t.Fatalf("unchanged text yields %q: %s", l.Kind, l.Text)
		}
	}
	if len(lines) != 3 {
		t.Fatalf("3 Zeilen erwartet, %d bekommen", len(lines))
	}
}

func TestChangedLineShowsAsDeleteThenAdd(t *testing.T) {
	got := render(textdiff.Lines("eins\nzwei\ndrei\n", "eins\nZWEI\ndrei\n"))
	want := " eins\n-zwei\n+ZWEI\n drei\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestInsertionKeepsSurroundingLinesAsContext(t *testing.T) {
	got := render(textdiff.Lines("eins\ndrei\n", "eins\nzwei\ndrei\n"))
	want := " eins\n+zwei\n drei\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

// An empty page against a full one: everything is new, nothing is deleted.
func TestEmptyOldTextIsAllAdditions(t *testing.T) {
	lines := textdiff.Lines("", "eins\nzwei\n")
	if len(lines) != 2 {
		t.Fatalf("2 Zeilen erwartet, %d bekommen", len(lines))
	}
	for _, l := range lines {
		if l.Kind != textdiff.KindAdd {
			t.Fatalf("%q statt add", l.Kind)
		}
	}
}

// The trailing line break must not produce a ghost line — otherwise every
// comparison reports a change nobody made.
func TestTrailingNewlineIsNotALine(t *testing.T) {
	withNewline := textdiff.Lines("eins\n", "eins\n")
	without := textdiff.Lines("eins", "eins")
	if len(withNewline) != 1 || len(without) != 1 {
		t.Fatalf("expected 1 row each, got %d and %d", len(withNewline), len(without))
	}
}

func TestLineNumbersFollowBothTexts(t *testing.T) {
	lines := textdiff.Lines("a\nb\n", "a\nx\nb\n")
	for _, l := range lines {
		switch {
		case l.Kind == textdiff.KindAdd && l.OldNo != 0:
			t.Fatalf("a new row carries an old id: %+v", l)
		case l.Kind == textdiff.KindDelete && l.NewNo != 0:
			t.Fatalf("the deleted row carries a new id: %+v", l)
		}
	}
	last := lines[len(lines)-1]
	if last.OldNo != 2 || last.NewNo != 3 {
		t.Fatalf("last row: old %d new %d, expected 2 and 3", last.OldNo, last.NewNo)
	}
}

func TestCompactReplacesLongUnchangedRunsWithOneMarker(t *testing.T) {
	var oldB, newB strings.Builder
	for i := 0; i < 30; i++ {
		oldB.WriteString("gleich\n")
		newB.WriteString("gleich\n")
	}
	oldB.WriteString("alt\n")
	newB.WriteString("neu\n")

	compact := textdiff.Compact(textdiff.Lines(oldB.String(), newB.String()), 3)
	var skips, contexts int
	for _, l := range compact {
		switch l.Kind {
		case textdiff.KindSkip:
			skips++
			if l.Count != 27 {
				t.Fatalf("the token stands for %d rows, expected 27", l.Count)
			}
		case textdiff.KindContext:
			contexts++
		}
	}
	if skips != 1 {
		t.Fatalf("%d Marken, 1 erwartet", skips)
	}
	if contexts != 3 {
		t.Fatalf("%d Kontextzeilen, 3 erwartet", contexts)
	}
}

// A short unchanged stretch stays standing: "2 lines left out" says less than
// the two lines themselves.
func TestCompactKeepsRunsShorterThanTheMarker(t *testing.T) {
	oldText := "a\ngleich\ngleich\nb\n"
	newText := "A\ngleich\ngleich\nB\n"
	for _, l := range textdiff.Compact(textdiff.Lines(oldText, newText), 0) {
		if l.Kind == textdiff.KindSkip {
			t.Fatalf("a short stretch was replaced by a marker")
		}
	}
}

func TestOversizedInputDegradesToWholesaleReplacement(t *testing.T) {
	var big strings.Builder
	for i := 0; i < textdiff.MaxLines+1; i++ {
		big.WriteString("zeile\n")
	}
	for _, l := range textdiff.Lines(big.String(), "kurz\n") {
		if l.Kind == textdiff.KindContext {
			t.Fatalf("over-large input yields context lines instead of a clean replacement")
		}
	}
}
