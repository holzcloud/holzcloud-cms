// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// An imported image gets its dimensions filled in afterwards.
//
// The import creates the row without a width and a height. Without those two
// numbers the HTML has no width/height and no srcset: the page jumps while it
// loads, and a phone fetches the original at full size.
func TestBackfillTraegtMasseUndFassungenNach(t *testing.T) {
	s, ws := newTestStore(t)
	data := t.TempDir()
	dir := filepath.Join(data, "media", strconv.FormatInt(ws, 10))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	testImage(t, filepath.Join(dir, "hof.png"), 1600, 900, image.Point{X: 800, Y: 450})

	// The way the import creates it: without dimensions.
	m, err := s.Create(context.Background(), ws, "hof.png", "hof.png", "image/png", 1234, "abc")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if m.Width != 0 || m.Height != 0 {
		t.Fatalf("die Vorbedingung stimmt nicht: Create setzt jetzt %dx%d", m.Width, m.Height)
	}

	done, failed, err := Backfill(context.Background(), s, data, 40, 100)
	if err != nil {
		t.Fatalf("Backfill: %v", err)
	}
	if done != 1 || failed != 0 {
		t.Fatalf("ergaenzt=%d fehlgeschlagen=%d; wollte 1 und 0", done, failed)
	}

	nach, err := s.GetByID(context.Background(), m.ID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if nach.Width != 1600 || nach.Height != 900 {
		t.Errorf("Masse = %dx%d; wollte 1600x900", nach.Width, nach.Height)
	}
	if v, err := s.VariantsFor(context.Background(), m.ID); err != nil || len(v) == 0 {
		t.Errorf("keine verkleinerten Fassungen: %v, %v", v, err)
	}

	// Ein zweiter Lauf findet nichts mehr — sonst liefe die Arbeit ewig im Kreis.
	done, _, err = Backfill(context.Background(), s, data, 40, 100)
	if err != nil || done != 0 {
		t.Errorf("zweiter Lauf: ergaenzt=%d, err=%v; wollte 0", done, err)
	}
}

// What can have no dimensions must not occupy the job on every tick.
func TestBackfillLaesstEinPDFLiegen(t *testing.T) {
	s, ws := newTestStore(t)
	data := t.TempDir()
	if _, err := s.Create(context.Background(), ws, "preise.pdf", "preise.pdf",
		"application/pdf", 99, "def"); err != nil {
		t.Fatalf("Create: %v", err)
	}
	done, failed, err := Backfill(context.Background(), s, data, 40, 100)
	if err != nil || done != 0 || failed != 0 {
		t.Errorf("ergaenzt=%d fehlgeschlagen=%d err=%v; ein PDF wird uebergangen", done, failed, err)
	}
}
