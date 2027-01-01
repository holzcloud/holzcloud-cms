// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

//go:build unix

package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The program is run as a process of its own, started with the umask a shell or
// a container usually has: the umask belongs to a process, and setting it in
// this one would prove nothing about main().
func TestTheProgramCreatesFilesOnlyItsUserCanRead(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	target := t.TempDir()

	cmd := exec.Command("sh", "-c", `umask 022; exec "$0" "$@"`, exe, "backup", target)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "HOLZCLOUD_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, runMainVariable+"=1", "HOLZCLOUD_DATA_DIR="+dataDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("holzcloud backup: %v\n%s", err, out)
	}

	for _, root := range []string{dataDir, target} {
		files := 0
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || path == root {
				return err
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			if !d.IsDir() {
				files++
			}
			if mode := info.Mode().Perm(); mode&0o077 != 0 {
				t.Errorf("%s has mode %o; only the program's user may read it", path, mode)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if files == 0 {
			t.Errorf("no file was created below %s, so nothing was checked there", root)
		}
	}
}
