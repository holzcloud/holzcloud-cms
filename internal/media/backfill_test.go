// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"context"
	"image"
	"image/png"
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

// Before the type followed the bytes, cropping a WebP picture wrote PNG and
// left the row saying image/webp. The media pass puts those rows right and
// touches nothing else.
func TestBackfillGivesAnEarlierWebPCropTheTypeOfItsBytes(t *testing.T) {
	ctx := context.Background()
	s, ws := newTestStore(t)
	data := t.TempDir()
	dir := filepath.Join(data, "media", strconv.FormatInt(ws, 10))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	webp, err := os.ReadFile(filepath.Join("testdata", "transparent.webp"))
	if err != nil {
		t.Fatal(err)
	}
	writePNG := func(name string) {
		f, err := os.Create(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 40, 30))); err != nil {
			t.Fatal(err)
		}
	}
	write := func(name string, b []byte) {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Measured already, so the pass has nothing else to do with the rows.
	seed := func(name string) *Media {
		m, err := s.Create(ctx, ws, name, name, "image/webp", 100, "hash-"+name)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if err := s.SaveVariants(ctx, dir, m.ID, 40, 30, nil); err != nil {
			t.Fatalf("SaveVariants: %v", err)
		}
		m, _ = s.GetByID(ctx, m.ID)
		return m
	}

	// Cropped under an older version: PNG bytes, the WebP upload beside them.
	wrong := seed("crop.webp")
	writePNG("crop.webp")
	write(SourceName("crop.webp"), webp)
	// Never cropped: WebP bytes, no original.
	plain := seed("plain.webp")
	write("plain.webp", webp)
	// Cropped and restored since: WebP bytes with an original still beside it.
	restored := seed("restored.webp")
	write("restored.webp", webp)
	write(SourceName("restored.webp"), webp)

	done, failed, err := Backfill(ctx, s, data, 40, 100)
	if err != nil || done != 1 || failed != 0 {
		t.Fatalf("done=%d failed=%d err=%v; want 1, 0, nil", done, failed, err)
	}
	check := func(name string, before *Media, wantType string, wantVersion int) {
		t.Helper()
		got, err := s.GetByID(ctx, before.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.MimeType != wantType || got.Version != wantVersion {
			t.Errorf("%s: type %q version %d; want %q and %d", name, got.MimeType, got.Version, wantType, wantVersion)
		}
	}
	check("crop", wrong, "image/png", wrong.Version+1)
	check("never cropped", plain, "image/webp", plain.Version)
	check("restored", restored, "image/webp", restored.Version)

	done, failed, err = Backfill(ctx, s, data, 40, 100)
	if err != nil || done != 0 || failed != 0 {
		t.Errorf("second pass: done=%d failed=%d err=%v; want 0, 0, nil", done, failed, err)
	}
	check("crop after second pass", wrong, "image/png", wrong.Version+1)
}
