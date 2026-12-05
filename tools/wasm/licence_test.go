// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// goroot asks the pinned toolchain where it lives, by a route of its own
// rather than through the function under test, so a mistake there cannot
// confirm itself.
func goroot(t *testing.T) string {
	t.Helper()
	cmd := exec.Command("go", "env", "GOROOT")
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN="+goToolchain, "GOENV=off")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go env GOROOT with %s: %v", goToolchain, err)
	}
	return strings.TrimSpace(string(out))
}

func lesen(t *testing.T, pfad string) []byte {
	t.Helper()
	b, err := os.ReadFile(pfad)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Every committed archive carries the Go runtime inside plugin.wasm, and the
// Go licence asks for its text with every binary copy. So every archive
// carries a LICENSE whose Go part is the toolchain's own LICENSE and PATENTS,
// byte for byte, and the repository's licence for the code that is ours.
func TestEveryShippedArchiveCarriesTheLicences(t *testing.T) {
	root := filepath.Join("..", "..")
	gr := goroot(t)
	goLicence := lesen(t, filepath.Join(gr, "LICENSE"))
	goPatents := lesen(t, filepath.Join(gr, "PATENTS"))
	ours := lesen(t, filepath.Join(root, "LICENSE"))

	n := 0
	for _, z := range ziele {
		if z.archiveFile == "" {
			continue
		}
		n++
		t.Run(z.name, func(t *testing.T) {
			zr, err := zip.OpenReader(filepath.Join(root, z.archiveFile))
			if err != nil {
				t.Fatal(err)
			}
			defer zr.Close()
			f, err := zr.Open(licenceName)
			if err != nil {
				t.Fatalf("%s has no %s: %v", z.archiveFile, licenceName, err)
			}
			text, err := io.ReadAll(f)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
			for name, want := range map[string][]byte{
				"GOROOT/LICENSE": goLicence, "GOROOT/PATENTS": goPatents, "LICENSE": ours,
			} {
				if !bytes.Contains(text, want) {
					t.Errorf("%s: the %s does not contain %s verbatim", z.archiveFile, licenceName, name)
				}
			}
			// The Go part is one block: LICENSE, the separator, PATENTS.
			block := append(append(append([]byte{}, goLicence...), []byte(trenner)...), goPatents...)
			if !bytes.Contains(text, block) {
				t.Errorf("%s: the Go LICENSE and PATENTS are not one contiguous block", z.archiveFile)
			}
			if !bytes.Contains(text, []byte(goToolchain)) {
				t.Errorf("%s: the %s does not name the toolchain %s", z.archiveFile, licenceName, goToolchain)
			}
		})
	}
	if n == 0 {
		t.Fatal("no archive in ziele — this test would pass over an empty set")
	}
}

// The text the tool assembles carries the pinned toolchain's files and the
// repository's own, verbatim.
func TestLizenzTextComesFromThePinnedToolchain(t *testing.T) {
	root := filepath.Join("..", "..")
	text, err := lizenzText(root)
	if err != nil {
		t.Fatalf("lizenzText: %v", err)
	}
	gr := goroot(t)
	for _, f := range []string{filepath.Join(gr, "LICENSE"), filepath.Join(gr, "PATENTS"), filepath.Join(root, "LICENSE")} {
		if !bytes.Contains(text, lesen(t, f)) {
			t.Errorf("lizenzText does not carry %s verbatim", f)
		}
	}
}
