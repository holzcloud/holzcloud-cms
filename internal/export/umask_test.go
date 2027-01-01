// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package export

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The program runs with umask 0077, and the export is the one thing it writes
// for somebody else: a web server has to be able to read it.
func TestAnExportStaysReadableUnderAPrivateUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	t.Cleanup(func() { syscall.Umask(old) })

	site := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html><a href="/a/b">b</a>`))
		case "/a/b":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(`<!doctype html>b`))
		default:
			http.NotFound(w, r)
		}
	})

	checkTree := func(t *testing.T, root string) {
		t.Helper()
		files := 0
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || path == root {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			want := os.FileMode(0o644)
			if d.IsDir() {
				want = 0o755
			} else {
				files++
			}
			if got := info.Mode().Perm(); got != want {
				t.Errorf("%s has mode %o; want %o", path, got, want)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if files != 2 {
			t.Errorf("%d files below %s; want 2", files, root)
		}
	}
	export := func(t *testing.T, dir string) {
		t.Helper()
		if _, err := Run(context.Background(), Options{Handler: site, Host: "site.test", Dir: dir}); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("a target that does not exist yet", func(t *testing.T) {
		base := t.TempDir()
		export(t, filepath.Join(base, "www", "site"))
		// Everything below base was created by the export, the missing parent
		// included.
		checkTree(t, base)
	})

	t.Run("a target that already exists keeps its mode", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "site")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		export(t, dir)
		info, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != 0o700 {
			t.Errorf("the existing target has mode %o; want it left at 700", got)
		}
		checkTree(t, dir)
	})
}
