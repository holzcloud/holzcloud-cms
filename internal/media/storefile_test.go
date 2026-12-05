// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A file is never seen under its media name before it is whole.
//
// A keep that the process does not live to finish, a public form's detached
// keep at shutdown or any upload when the service is killed, used to leave a
// half-written file under the name a record would point at. StoreFile now
// writes beside it under a temporary name and renames it when it is complete,
// so the media name holds either the whole file or nothing; a cut read leaves
// nothing at all.
func TestStoreFileNeverShowsAHalfWrittenFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "media", "1")
	dest := filepath.Join(dir, "halb.pdf")
	chunk := bytes.Repeat([]byte("x"), 64<<10)

	r, w := io.Pipe()
	done := make(chan error, 1)
	go func() {
		_, _, err := StoreFile(r, dest, 1<<20)
		done <- err
	}()
	// The write returns once StoreFile has read the chunk: the copy is under
	// way and not finished.
	if _, err := w.Write(chunk); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("half-way through, the media name exists (%v); it must not before the file is whole", err)
	}
	w.CloseWithError(errors.New("the sender went away"))
	if err := <-done; err == nil {
		t.Fatal("StoreFile of a cut read succeeded")
	}
	if names := dirEntries(t, dir); len(names) != 0 {
		t.Errorf("a cut read left %v", names)
	}

	// A whole file is there under its name, with nothing beside it, and with
	// the mode os.Create would have given it.
	written, _, err := StoreFile(bytes.NewReader(chunk), dest, 1<<20)
	if err != nil || written != int64(len(chunk)) {
		t.Fatalf("StoreFile = %d, %v", written, err)
	}
	if got, err := os.ReadFile(dest); err != nil || !bytes.Equal(got, chunk) {
		t.Errorf("the stored file differs: %v", err)
	}
	if names := dirEntries(t, dir); len(names) != 1 {
		t.Errorf("files %v, want only the stored one", names)
	}
	ref := filepath.Join(t.TempDir(), "ref")
	f, err := os.Create(ref)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	want, _ := os.Stat(ref)
	if got, err := os.Stat(dest); err != nil || got.Mode().Perm() != want.Mode().Perm() {
		t.Errorf("mode %v, want %v as os.Create gives (%v)", got.Mode().Perm(), want.Mode().Perm(), err)
	}

	// Over the limit: refused, and nothing is left.
	if _, _, err := StoreFile(bytes.NewReader(chunk), filepath.Join(dir, "gross.pdf"), 1<<10); err == nil {
		t.Error("a file over the limit was stored")
	}
	if names := dirEntries(t, dir); len(names) != 1 {
		t.Errorf("an oversize file left %v", names)
	}
}

// What a killed process left half-written goes at the next start, and nothing
// else in the media directories does.
func TestSweepPartialsRemovesOnlyWhatStoreFileLeftHalfWritten(t *testing.T) {
	dataDir := t.TempDir()
	site := filepath.Join(dataDir, "media", "7")
	if err := os.MkdirAll(site, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{partialPrefix + "0123456789abcdef", "0123456789abcdef0123456789abcdef.pdf", "thumb-a.webp"} {
		if err := os.WriteFile(filepath.Join(site, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// One that is still being written is not an hour old and stays then.
	if n, err := SweepPartials(dataDir, time.Hour); err != nil || n != 0 {
		t.Errorf("hourly sweep of a fresh partial = %d, %v; want 0", n, err)
	}
	n, err := SweepPartials(dataDir, 0)
	if err != nil || n != 1 {
		t.Errorf("SweepPartials = %d, %v; want 1", n, err)
	}
	if names := dirEntries(t, site); len(names) != 2 {
		t.Errorf("left %v, want the media file and the copy", names)
	}
	if n, err := SweepPartials(t.TempDir(), 0); err != nil || n != 0 {
		t.Errorf("no media directory: %d, %v", n, err)
	}
}
