// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package public

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
)

// A file the detached keep cannot write leaves a line in the log.
//
// keepOne drops that file and goes on, because the plugin has already decided
// the message is real; but the visitor is told it was sent, and without a line
// the operator cannot tell a message that arrived without its attachment from
// one that never had any. The line names the plugin and the website and the
// error, and nothing the sender chose.
func TestAFileTheKeepCannotWriteIsLogged(t *testing.T) {
	var logged bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	h, ws := boundsCase(t, 5<<20, 50<<20)
	// The spool file is gone before the keep reads it, so KeepPending fails.
	keepHook = func() {
		for path := range spoolFiles(t, h.dataDir) {
			os.Remove(path)
		}
	}
	t.Cleanup(func() { keepHook = nil })

	pdf := append([]byte("%PDF-1.4\n"), make([]byte, 4<<10)...)
	body, ctype := rawMultipart(t, false, fld("name", "Anna"), filePart("anhang", "rechnung.pdf", pdf))
	_, keeper, took, refused := takeBody(t, h, ws, body, ctype)
	if !took || refused != nil || len(keeper.List()) != 1 {
		t.Fatalf("took=%v refused=%+v listed=%d", took, refused, len(keeper.List()))
	}

	kept, err := keeper.Keep(context.Background())
	if err != nil || len(kept) != 0 {
		t.Fatalf("Keep = %+v, %v; want no file and no error", kept, err)
	}

	out := logged.String()
	for _, want := range []string{
		"the file could not be kept", "plugin=kontaktformular",
		fmt.Sprintf("website=%d", ws.ID), "error=",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the log lacks %q:\n%s", want, out)
		}
	}
	if n := strings.Count(out, "the file could not be kept"); n != 1 {
		t.Errorf("%d lines for one lost file, want 1:\n%s", n, out)
	}
	if strings.Contains(out, "rechnung.pdf") {
		t.Errorf("the log carries the sender's file name:\n%s", out)
	}
}
