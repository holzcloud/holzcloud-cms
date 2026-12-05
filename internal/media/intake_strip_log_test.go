// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logged
}

// A photograph whose metadata cannot be removed is still stored as it came, and
// the operator is told.
//
// PrepareUpload and prepareBytes hand the strip error back next to the
// unstripped reader and say "the caller logs it"; KeepPending was the caller
// and dropped it, so a photograph stored with its camera data left no trace.
// The line names the kind and the error and never the sender's file name.
func TestAFailedStripIsLoggedAndTheFileIsStillKept(t *testing.T) {
	broken := []byte("nicht wirklich ein jpeg")
	const logLine = "camera metadata could not be removed"

	kept := func(t *testing.T, in *Intake, dataDir string, s *Store, ws int64) {
		t.Helper()
		pending, err := in.KeepPending(context.Background(), s, ws, "kontaktformular", dataDir)
		if err != nil {
			t.Fatalf("KeepPending: %v", err)
		}
		defer pending.Abandon()
		stored, err := os.ReadFile(filepath.Join(dataDir, "media", strconv.FormatInt(ws, 10), in.Filename))
		if err != nil {
			t.Fatalf("the file is not on the disk: %v", err)
		}
		if !bytes.Equal(stored, broken) {
			t.Errorf("stored %q, want the bytes as they came", stored)
		}
	}

	t.Run("content", func(t *testing.T) {
		logged := captureLog(t)
		s, ws := newTestStore(t)
		in := &Intake{
			MimeType: "image/jpeg", OriginalName: "urlaub.jpg", Filename: "a1b2c3d4e5f6.jpg",
			Size: int64(len(broken)), content: broken, limit: 1 << 20,
		}
		kept(t, in, t.TempDir(), s, ws)
		out := logged.String()
		if !strings.Contains(out, logLine) || !strings.Contains(out, "mime=image/jpeg") {
			t.Errorf("the log does not say the strip failed:\n%s", out)
		}
		if strings.Contains(out, "urlaub.jpg") {
			t.Errorf("the log carries the sender's file name:\n%s", out)
		}
	})

	t.Run("spool", func(t *testing.T) {
		logged := captureLog(t)
		s, ws := newTestStore(t)
		spool := filepath.Join(t.TempDir(), "part-1")
		if err := os.WriteFile(spool, broken, 0o600); err != nil {
			t.Fatal(err)
		}
		in := &Intake{
			MimeType: "image/jpeg", OriginalName: "urlaub.jpg", Filename: "a1b2c3d4e5f7.jpg",
			Size: int64(len(broken)), limit: 1 << 20, spool: spool,
		}
		kept(t, in, t.TempDir(), s, ws)
		out := logged.String()
		if !strings.Contains(out, logLine) || !strings.Contains(out, "mime=image/jpeg") {
			t.Errorf("the log does not say the strip failed:\n%s", out)
		}
		if strings.Contains(out, "urlaub.jpg") {
			t.Errorf("the log carries the sender's file name:\n%s", out)
		}
	})

	t.Run("a clean PNG logs nothing", func(t *testing.T) {
		logged := captureLog(t)
		s, ws := newTestStore(t)
		spool := t.TempDir()
		in, err := CheckStream(bytes.NewReader(realPNG(t)), "bild.png", Limits{Image: 1 << 20, Video: 8 << 20}, spool)
		if err != nil {
			t.Fatalf("CheckStream: %v", err)
		}
		defer in.Discard()
		pending, err := in.KeepPending(context.Background(), s, ws, "kontaktformular", t.TempDir())
		if err != nil {
			t.Fatalf("KeepPending: %v", err)
		}
		pending.Abandon()
		if out := logged.String(); strings.Contains(out, logLine) {
			t.Errorf("a clean file was reported:\n%s", out)
		}
	})
}
