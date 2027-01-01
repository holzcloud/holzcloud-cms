// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package bundle

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// zeros is an endless run of zero bytes, so that a large file can be built
// without one lying in the tree.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// archiveOf writes a manifest and whatever fill adds behind it.
func archiveOf(t *testing.T, m Manifest, fill func(*zip.Writer) error) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(ManifestName)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewEncoder(w).Encode(m); err != nil {
		t.Fatal(err)
	}
	if fill != nil {
		if err := fill(zw); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// refused imports an archive that has to be turned away as a whole: an error
// that says why, no website and no media directory.
func refused(t *testing.T, s Stores, archive []byte, why string) {
	t.Helper()
	ctx := context.Background()
	_, err := Import(ctx, s, bytes.NewReader(archive), int64(len(archive)), "")
	if err == nil || !strings.Contains(err.Error(), why) {
		t.Errorf("Import answered %v, want an error with %q", err, why)
	}
	sites, err := s.Domains.ListWebsites(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(sites) != 0 {
		t.Errorf("%d websites after a refused archive, want none", len(sites))
	}
	if _, err := os.Stat(filepath.Join(s.DataDir, "media")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a media directory was made for a refused archive (%v)", err)
	}
}

// A small archive can list one well-compressed file many times over. What
// counts is what it unpacks to.
func TestImportRefusesMoreThanTheBudget(t *testing.T) {
	const times = MaxUnpackedBytes/MaxMediaBytes + 1
	m := Manifest{Version: Version, Site: Site{Name: "Gross"}}
	for range times {
		m.Media = append(m.Media, Media{Filename: "gross.png"})
	}
	archive := archiveOf(t, m, func(zw *zip.Writer) error {
		w, err := zw.Create(MediaDir + "gross.png")
		if err != nil {
			return err
		}
		_, err = io.CopyN(w, zeros{}, MaxMediaBytes)
		return err
	})
	if len(archive) > 1<<20 {
		t.Fatalf("the archive is %d bytes, it was meant to be small", len(archive))
	}
	refused(t, newStores(t), archive, "at most 1024 MB")
}

func TestImportRefusesTooManyMediaFiles(t *testing.T) {
	m := Manifest{Version: Version, Site: Site{Name: "Viele"}}
	for i := range MaxMediaFiles + 1 {
		m.Media = append(m.Media, Media{Filename: fmt.Sprintf("%d.png", i)})
	}
	refused(t, newStores(t), archiveOf(t, m, nil), "the archive holds 10001 files")
}

func TestImportRefusesTooManyEntries(t *testing.T) {
	archive := archiveOf(t, Manifest{Version: Version, Site: Site{Name: "Viele"}},
		func(zw *zip.Writer) error {
			for i := range maxArchiveEntries {
				if _, err := zw.Create(fmt.Sprintf("x/%d", i)); err != nil {
					return err
				}
			}
			return nil
		})
	refused(t, newStores(t), archive, "the archive holds 20001 files")
}

// An export stores its media uncompressed, so an archive larger than the budget
// is allowed what it weighs itself.
func TestTheBudgetIsNeverBelowTheArchiveItself(t *testing.T) {
	for _, c := range []struct{ size, want int64 }{
		{0, 1 << 30},
		{4096, 1 << 30},
		{1 << 30, 1 << 30},
		{3 << 30, 3 << 30},
	} {
		if got := unpackBudget(c.size); got != c.want {
			t.Errorf("unpackBudget(%d) = %d, want %d", c.size, got, c.want)
		}
	}
}

func TestImportKeepsTheFreeSpaceFloor(t *testing.T) {
	first, second := pngBytes("das eine bild"), pngBytes("das andere, etwas längere bild")
	m := Manifest{Version: Version, Site: Site{Name: "Platz"},
		Media: []Media{{Filename: "a.png"}, {Filename: "b.png"}}}
	archive := archiveOf(t, m, func(zw *zip.Writer) error {
		for name, data := range map[string][]byte{"a.png": first, "b.png": second} {
			w, err := zw.Create(MediaDir + name)
			if err != nil {
				return err
			}
			if _, err := w.Write(data); err != nil {
				return err
			}
		}
		return nil
	})
	const floor = 1000
	need := uint64(floor + len(first) + len(second))
	free := func(n uint64) func() (uint64, error) {
		return func() (uint64, error) { return n, nil }
	}

	accepted := func(t *testing.T, s Stores) {
		t.Helper()
		report, err := Import(context.Background(), s, bytes.NewReader(archive), int64(len(archive)), "")
		if err != nil {
			t.Fatalf("Import: %v", err)
		}
		if report.Media != 2 {
			t.Errorf("%d files arrived, want 2: %v", report.Media, report.Warnings)
		}
	}

	t.Run("exactly enough", func(t *testing.T) {
		s := newStores(t)
		s.FreeBytes, s.MinFreeBytes = free(need), floor
		accepted(t, s)
	})
	t.Run("one byte less", func(t *testing.T) {
		s := newStores(t)
		s.FreeBytes, s.MinFreeBytes = free(need-1), floor
		refused(t, s, archive, "not enough free disk space")
	})
	t.Run("already below the floor", func(t *testing.T) {
		s := newStores(t)
		s.FreeBytes, s.MinFreeBytes = free(1<<62), math.MaxUint64
		refused(t, s, archive, "not enough free disk space")
	})
	t.Run("free space unknown", func(t *testing.T) {
		s := newStores(t)
		s.FreeBytes = func() (uint64, error) { return 0, errors.New("statfs failed") }
		refused(t, s, archive, "could not be determined")
	})
	t.Run("no check", func(t *testing.T) {
		s := newStores(t)
		s.MinFreeBytes = math.MaxUint64
		accepted(t, s)
	})
}

// The budget adds up the sizes the archive declares. That holds only as long as
// an entry cannot deliver more than it declares.
func TestImportRefusesAnEntryThatDeliversMoreThanItDeclares(t *testing.T) {
	data := pngBytes("viel mehr, als im verzeichnis steht")
	m := Manifest{Version: Version, Site: Site{Name: "Falsch"},
		Media: []Media{{Filename: "a.png"}}}
	archive := archiveOf(t, m, func(zw *zip.Writer) error {
		w, err := zw.CreateRaw(&zip.FileHeader{
			Name: MediaDir + "a.png", Method: zip.Store,
			CRC32:            crc32.ChecksumIEEE(data),
			CompressedSize64: uint64(len(data)), UncompressedSize64: 4,
		})
		if err != nil {
			return err
		}
		_, err = w.Write(data)
		return err
	})
	s := newStores(t)
	report, err := Import(context.Background(), s, bytes.NewReader(archive), int64(len(archive)), "")
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Media != 0 || !warned(report, "damaged") {
		t.Errorf("%d files stored, warnings %v", report.Media, report.Warnings)
	}
	if _, err := os.Stat(filepath.Join(s.DataDir, "media", fmt.Sprint(report.WebsiteID), "a.png")); err == nil {
		t.Error("the file was written to disk")
	}
}

// A file over the limit is left out and named, never stored cut off. The
// manifest carries no checksum here, which would otherwise notice the cut.
func TestImportSkipsAFileOverTheSizeLimit(t *testing.T) {
	m := Manifest{Version: Version, Site: Site{Name: "Lang"},
		Media: []Media{{Filename: "lang.png"}}}
	archive := archiveOf(t, m, func(zw *zip.Writer) error {
		w, err := zw.Create(MediaDir + "lang.png")
		if err != nil {
			return err
		}
		head := pngBytes("")
		if _, err := w.Write(head); err != nil {
			return err
		}
		_, err = io.CopyN(w, zeros{}, MaxMediaBytes+1-int64(len(head)))
		return err
	})
	s := newStores(t)
	report, err := Import(context.Background(), s, bytes.NewReader(archive), int64(len(archive)), "")
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Media != 0 || !warned(report, "larger than 64 MB") {
		t.Errorf("%d files stored, warnings %v", report.Media, report.Warnings)
	}
	if _, err := os.Stat(filepath.Join(s.DataDir, "media", fmt.Sprint(report.WebsiteID), "lang.png")); err == nil {
		t.Error("the file was written to disk")
	}
}
