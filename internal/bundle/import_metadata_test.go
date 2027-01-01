// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package bundle

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/media"
)

// position is what a camera writes about where a picture was taken, as far as
// this test needs it: something to look for.
const position = "+47.3769+008.5417/"

// jpegWithPosition is a real JPEG with an Exif segment behind the start of the
// image, which is where a camera puts it.
func jpegWithPosition(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewGray(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	plain := buf.Bytes()

	payload := append([]byte("Exif\x00\x00"), position...)
	segment := binary.BigEndian.AppendUint16([]byte{0xFF, 0xE1}, uint16(len(payload)+2))
	segment = append(segment, payload...)

	return bytes.Join([][]byte{plain[:2], segment, plain[2:]}, nil)
}

// mp4WithPosition is a small film with the position in moov/udta.
func mp4WithPosition() []byte {
	box := func(name string, payload []byte) []byte {
		out := binary.BigEndian.AppendUint32(nil, uint32(8+len(payload)))
		out = append(out, name...)
		return append(out, payload...)
	}
	return bytes.Join([][]byte{
		box("ftyp", []byte("mp42\x00\x00\x00\x00")),
		box("moov", box("udta", []byte(position))),
		box("mdat", []byte("filmdaten")),
	}, nil)
}

// archiveWithFiles writes an archive with the given files, each listed in the
// manifest with the checksum of exactly these bytes.
func archiveWithFiles(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	m := Manifest{Version: Version, Site: Site{Name: "Kamera"}}
	for name, data := range files {
		m.Media = append(m.Media, Media{Filename: name, OriginalName: name, SHA256: hashBytes(data)})
	}
	return archiveOf(t, m, func(zw *zip.Writer) error {
		for name, data := range files {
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
}

func storedFile(t *testing.T, s Stores, websiteID int64, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.DataDir, "media", strconv.FormatInt(websiteID, 10), name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// An archive somebody else wrote can carry pictures straight off a camera. They
// are served to everybody once imported, so the camera data comes off, as it
// does on upload.
func TestImportRemovesCameraData(t *testing.T) {
	ctx := context.Background()
	s := newStores(t)
	files := map[string][]byte{"bild.jpg": jpegWithPosition(t), "film.mp4": mp4WithPosition()}
	for name, data := range files {
		if !bytes.Contains(data, []byte(position)) {
			t.Fatalf("%s carries no position, this test would prove nothing", name)
		}
	}
	archive := archiveWithFiles(t, files)

	report, err := Import(ctx, s, bytes.NewReader(archive), int64(len(archive)), "")
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Media != 2 || len(report.Warnings) != 0 {
		t.Fatalf("%d files arrived, warnings %v", report.Media, report.Warnings)
	}
	for name := range files {
		stored := storedFile(t, s, report.WebsiteID, name)
		if bytes.Contains(stored, []byte(position)) {
			t.Errorf("%s still carries the position", name)
		}
		record, err := s.Media.GetByFilename(ctx, report.WebsiteID, name)
		if err != nil || record == nil {
			t.Fatalf("%s: no record: %v", name, err)
		}
		if record.SizeBytes != int64(len(stored)) || record.ContentHash != hashBytes(stored) {
			t.Errorf("%s: the record says %d bytes with hash %s, the file is %d bytes with hash %s",
				name, record.SizeBytes, record.ContentHash, len(stored), hashBytes(stored))
		}
	}

	// Out and in again: the export declares the recorded hash, so a record of
	// other bytes than the stored ones would be reported as corrupt.
	again := exportTo(t, s, report.WebsiteID)
	second, err := Import(ctx, s, bytes.NewReader(again), int64(len(again)), "Kopie")
	if err != nil {
		t.Fatalf("second Import: %v", err)
	}
	if second.Media != 2 || warned(second, "corrupt") {
		t.Errorf("%d files arrived again, warnings %v", second.Media, second.Warnings)
	}
}

// The checksum is one of the bytes in the archive, so it is checked before
// anything is taken out of them.
func TestTheChecksumIsCheckedBeforeTheCameraDataComesOff(t *testing.T) {
	data := jpegWithPosition(t)
	stripped, err := media.StripMetadata(data, "image/jpeg")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(stripped, data) {
		t.Fatal("the strip changes nothing, this test would prove nothing")
	}
	archive := archiveOf(t, Manifest{Version: Version, Site: Site{Name: "Summe"},
		Media: []Media{{Filename: "bild.jpg", SHA256: hashBytes(stripped)}},
	}, func(zw *zip.Writer) error {
		w, err := zw.Create(MediaDir + "bild.jpg")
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
	if report.Media != 0 || !warned(report, "corrupt") {
		t.Errorf("%d files stored, warnings %v", report.Media, report.Warnings)
	}
}

// A file the strip cannot read is stored as it came, as on upload.
func TestImportKeepsAFileTheStripCannotRead(t *testing.T) {
	data := pngBytes("kein richtiges bild")
	archive := archiveWithFiles(t, map[string][]byte{"a.png": data})
	s := newStores(t)
	report, err := Import(context.Background(), s, bytes.NewReader(archive), int64(len(archive)), "")
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if report.Media != 1 || len(report.Warnings) != 0 {
		t.Fatalf("%d files arrived, warnings %v", report.Media, report.Warnings)
	}
	if !bytes.Equal(storedFile(t, s, report.WebsiteID, "a.png"), data) {
		t.Error("the file was changed")
	}
}
