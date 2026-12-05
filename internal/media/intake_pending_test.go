// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package media

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// A file kept in two halves is seen by nobody until it is committed, and an
// abandoned one leaves neither a record nor a file. A second keep of the same
// bytes, made after the first was
// abandoned, gets a record of its own and not the one taken back.
func TestAnAbandonedKeepLeavesNothingAndIsNeverFound(t *testing.T) {
	data := realPNG(t)
	dataDir := t.TempDir()
	store, websiteID := newTestStore(t)
	ctx := context.Background()
	limits := Limits{Image: 1 << 20, Video: 8 << 20}
	check := func() *Intake {
		in, err := CheckStream(bytes.NewReader(data), "bild.png", limits, t.TempDir())
		if err != nil {
			t.Fatalf("CheckStream: %v", err)
		}
		return in
	}
	siteDir := filepath.Join(dataDir, "media", strconv.FormatInt(websiteID, 10))

	pending, err := check().KeepPending(ctx, store, websiteID, "kontaktformular", dataDir)
	if err != nil || pending.Existed {
		t.Fatalf("KeepPending = %v, existed %v", err, pending != nil && pending.Existed)
	}
	if _, err := os.Stat(filepath.Join(siteDir, pending.Media.Filename)); err != nil {
		t.Fatalf("the pending file is not written: %v", err)
	}
	// Not committed: a reader sees no record.
	if m, err := store.FindByHashFor(ctx, websiteID, "kontaktformular", pending.Media.ContentHash); err != nil || m != nil {
		t.Errorf("an uncommitted record was found: %+v, %v", m, err)
	}
	pending.Abandon()
	pending.Abandon() // a second one does nothing
	if err := pending.Commit(); err != nil {
		t.Errorf("Commit after Abandon = %v, want nothing to do", err)
	}
	if m, err := store.GetByID(ctx, pending.Media.ID); err != nil || m != nil {
		t.Errorf("an abandoned record is there: %+v, %v", m, err)
	}
	if names := dirEntries(t, siteDir); len(names) != 0 {
		t.Errorf("an abandoned keep left %v", names)
	}

	// The same bytes again, committed: a record of their own, with a file.
	m, existed, err := check().KeepFor(ctx, store, websiteID, "kontaktformular", dataDir)
	if err != nil || existed {
		t.Fatalf("KeepFor = %v, existed %v", err, existed)
	}
	if got, err := store.GetByID(ctx, m.ID); err != nil || got == nil {
		t.Fatalf("the committed record is missing: %v", err)
	}

	// And a third time: the committed one is found, and abandoning that
	// answer takes nothing away.
	again, err := check().KeepPending(ctx, store, websiteID, "kontaktformular", dataDir)
	if err != nil || !again.Existed || again.Media.ID != m.ID {
		t.Fatalf("KeepPending of stored bytes = %+v, %v; want media %d, existed", again, err, m.ID)
	}
	again.Abandon()
	if got, err := store.GetByID(ctx, m.ID); err != nil || got == nil {
		t.Errorf("abandoning a found record removed it: %v", err)
	}
	if names := dirEntries(t, siteDir); len(names) != 1 || names[0] != m.Filename {
		t.Errorf("files %v, want only %s", names, m.Filename)
	}
}
