// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/domain"
	"github.com/holzcloud/holzcloud-cms/internal/plugin"
)

// A keep that came too late never takes away a file that another keep of the
// same bytes was given.
//
// Two submissions to the same form carry the same file. The first keep has
// written and recorded its copy when the plugin's call runs out, so Keep has
// answered without it. A second keep of the same bytes looks them up meanwhile.
// The keep used to delete the row it had recorded once it found it was late,
// and the second keep had by then been answered with that row as a file that
// already existed: its message named a file that was gone, and the freed id
// could be given to the next upload. Now a late keep never commits its record,
// so no other keep can be told about it.
func TestALateKeepNeverTakesTheFileASameBytesKeepWasGiven(t *testing.T) {
	h, ws := behindAProxy(t)
	content := append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte("dieselben Bytes "), 16<<10)...)
	take := func(ip string) *attachmentKeeper {
		body, ctype := rawMultipart(t, false, filePart("anhang", "gleich.pdf", content))
		_, k, took, refused := takeBody(t, h, ws, body, ctype, via(ip))
		if !took || refused != nil {
			t.Fatalf("take from %s: took=%v refused=%+v", ip, took, refused)
		}
		return k
	}
	first, second := take("2001:db8:a::1"), take("2001:db8:b::1")

	recorded := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	var calls atomic.Int32
	keptHook = func() {
		// The first keep stops with its copy written and recorded; every
		// other one goes on.
		if calls.Add(1) == 1 {
			close(recorded)
			<-release
		}
	}
	t.Cleanup(func() { keptHook = nil })
	t.Cleanup(letGo)

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(keepMargin+500*time.Millisecond))
	defer cancel()
	firstAnswer := make(chan []plugin.KeptFile, 1)
	go func() {
		kept, _ := first.Keep(ctx)
		firstAnswer <- kept
	}()
	select {
	case <-recorded:
	case <-time.After(10 * time.Second):
		t.Fatal("the first keep never recorded its file")
	}
	select {
	case kept := <-firstAnswer:
		if len(kept) != 0 {
			t.Fatalf("the first keep answered %+v, want nothing: it was late", kept)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the first keep did not answer at its deadline")
	}

	// The second keep of the same bytes, while the late one still holds its
	// copy. It may finish at once or wait for the late one to settle; either
	// way, the file it is given must stay.
	secondAnswer := make(chan []plugin.KeptFile, 1)
	go func() {
		kept, _ := second.Keep(context.Background())
		secondAnswer <- kept
	}()
	var keptSecond []plugin.KeptFile
	answered := false
	select {
	case keptSecond = <-secondAnswer:
		answered = true
	case <-time.After(500 * time.Millisecond):
	}
	letGo()
	if !answered {
		select {
		case keptSecond = <-secondAnswer:
		case <-time.After(10 * time.Second):
			t.Fatal("the second keep never answered")
		}
	}
	waitSettled(t, first)
	waitSettled(t, second)

	if len(keptSecond) != 1 {
		t.Fatalf("the second keep answered %+v, want its one file", keptSecond)
	}
	id := keptSecond[0].MediaID
	rows := pluginMedia(t, h, ws)
	if len(rows) != 1 {
		t.Fatalf("plugin media rows %v, want exactly the second keep's %d", rows, id)
	}
	filename, ok := rows[id]
	if !ok {
		t.Fatalf("the second keep was given media %d, which is not in the database (rows %v)", id, rows)
	}
	if _, err := os.Stat(filepath.Join(mediaDir(h, ws), filename)); err != nil {
		t.Errorf("media %d has no file: %v", id, err)
	}
	if names := dirNames(t, mediaDir(h, ws)); len(names) != 1 {
		t.Errorf("files in the media directory %v, want the one the second keep was given", names)
	}
	first.Close()
	second.Close()
	if left := spoolEntries(t, h.dataDir); len(left) != 0 {
		t.Errorf("the spool still holds %v", left)
	}
	if inside, keys := held(h.uploads); inside != 0 || keys != 0 {
		t.Errorf("inside=%d keys=%d after both keeps", inside, keys)
	}
}

// A keep that comes too late with a recorded file leaves neither the row nor
// the file behind, even when its own time is used up by then.
// The cleanup used to run on the keep's own context; with that
// context expired, the delete failed and left a row and a file no message
// names.
func TestALateKeepAtTheEndOfItsBoundLeavesNoRowAndNoFile(t *testing.T) {
	h, ws := behindAProxy(t)
	body, ctype := rawMultipart(t, false,
		filePart("anhang", "spaet.pdf", append([]byte("%PDF-1.4\n"), bytes.Repeat([]byte("zu spaet "), 8<<10)...)))
	_, keeper, took, refused := takeBody(t, h, ws, body, ctype, via("2001:db8:c::1"))
	if !took || refused != nil {
		t.Fatalf("took=%v refused=%+v", took, refused)
	}
	keeper.bound = 1500 * time.Millisecond

	recorded := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	letGo := func() { once.Do(func() { close(release) }) }
	keptHook = func() {
		close(recorded)
		<-release
	}
	t.Cleanup(func() { keptHook = nil })
	t.Cleanup(letGo)

	start := time.Now()
	ctx, cancel := context.WithDeadline(context.Background(), start.Add(keepMargin+500*time.Millisecond))
	defer cancel()
	answer := make(chan []plugin.KeptFile, 1)
	go func() {
		kept, _ := keeper.Keep(ctx)
		answer <- kept
	}()
	select {
	case <-recorded:
	case <-time.After(10 * time.Second):
		t.Fatal("the keep never recorded its file")
	}
	select {
	case kept := <-answer:
		if len(kept) != 0 {
			t.Fatalf("Keep answered %+v, want nothing: it was late", kept)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Keep did not answer at its deadline")
	}
	// The keep's own bound runs out while it still holds the file.
	time.Sleep(time.Until(start.Add(keeper.bound + 300*time.Millisecond)))
	letGo()
	waitSettled(t, keeper)

	if rows := pluginMedia(t, h, ws); len(rows) != 0 {
		t.Errorf("plugin media rows %v after a late keep, want none", rows)
	}
	if names := dirNames(t, mediaDir(h, ws)); len(names) != 0 {
		t.Errorf("files in the media directory %v after a late keep, want none", names)
	}
	keeper.Close()
	if left := spoolEntries(t, h.dataDir); len(left) != 0 {
		t.Errorf("the spool still holds %v", left)
	}
	if inside, keys := held(h.uploads); inside != 0 || keys != 0 {
		t.Errorf("inside=%d keys=%d after the keep", inside, keys)
	}
}

// waitSettled waits until the keeper's keep has ended, if one ran.
func waitSettled(t *testing.T, k *attachmentKeeper) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		k.mu.Lock()
		keeping := k.keeping
		k.mu.Unlock()
		if !keeping {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the keep never ended")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// pluginMedia is the media the contact form owns on a website, id to file name.
func pluginMedia(t *testing.T, h *Handler, ws *domain.Website) map[int64]string {
	t.Helper()
	rows, err := h.mediaStore.DB.Read.Query(
		`SELECT id, filename FROM media WHERE owner_plugin = 'kontaktformular' AND website_id = ?`, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[int64]string{}
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			t.Fatal(err)
		}
		got[id] = name
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}

// mediaDir is the website's media directory.
func mediaDir(h *Handler, ws *domain.Website) string {
	return filepath.Join(h.dataDir, "media", strconv.FormatInt(ws.ID, 10))
}

// dirNames lists a directory, none when it does not exist.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}
