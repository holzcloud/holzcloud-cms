// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package plugin

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A plugin's module is compiled code, and compiled Go carries the Go runtime,
// whose licence asks for its text to travel with every binary copy. The
// archive therefore has one place for that text: a root entry named LICENSE.
func TestALicenceAtTheRootIsAdmitted(t *testing.T) {
	text := []byte("plugin.wasm contains the Go runtime.\n\nCopyright 2009 The Go Authors.\n")
	p, err := lies(t, archiveFile(t, goodManifest(), map[string][]byte{
		ModuleName:  wasm,
		LicenseName: text,
	}))
	if err != nil {
		t.Fatalf("an archive with a LICENSE was refused: %v", err)
	}
	if !bytes.Equal(p.License, text) {
		t.Errorf("License = %q, want %q", p.License, text)
	}
	// Not an asset: the licence is for whoever passes the archive on, and
	// nothing under /plugin-assets/ answers with it.
	if _, ok := p.Assets[LicenseName]; ok {
		t.Error("the licence was taken for an asset")
	}
}

func TestALicenceIsOptional(t *testing.T) {
	p, err := lies(t, archiveFile(t, goodManifest(), map[string][]byte{ModuleName: wasm}))
	if err != nil {
		t.Fatalf("an archive without a LICENSE was refused: %v", err)
	}
	if p.License != nil {
		t.Errorf("License = %q, want none", p.License)
	}
}

// Only the one name. A second licence file, or the same one under another
// spelling, is still a file the host does not understand.
func TestOtherRootEntriesAreStillRefused(t *testing.T) {
	for _, name := range []string{"LICENSE.txt", "license", "LICENCE", "COPYING", "NOTICE", "docs/LICENSE"} {
		t.Run(name, func(t *testing.T) {
			a := archiveFile(t, goodManifest(), map[string][]byte{
				ModuleName: wasm, LicenseName: []byte("text"), name: []byte("text"),
			})
			if _, err := lies(t, a); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("wanted %q named and refused, got: %v", name, err)
			}
		})
	}
}

func TestALicenceMustBeText(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty":         {},
		"not UTF-8":     {0xff, 0xfe, 'a'},
		"a NUL in it":   []byte("Copyright\x00"),
		"over the size": bytes.Repeat([]byte("a"), MaxLicenseBytes+1),
	} {
		t.Run(name, func(t *testing.T) {
			a := archiveFile(t, goodManifest(), map[string][]byte{ModuleName: wasm, LicenseName: data})
			if _, err := lies(t, a); err == nil || !strings.Contains(err.Error(), LicenseName) {
				t.Errorf("wanted the licence refused by name, got: %v", err)
			}
		})
	}
	// Exactly at the ceiling still reads.
	a := archiveFile(t, goodManifest(), map[string][]byte{
		ModuleName: wasm, LicenseName: bytes.Repeat([]byte("a"), MaxLicenseBytes),
	})
	if _, err := lies(t, a); err != nil {
		t.Errorf("a licence exactly at the ceiling was refused: %v", err)
	}
}

// An installed plugin keeps its licence beside its module, so a copy of the
// data directory — a backup, a move to another server — still carries it.
// Removing the plugin takes it along with everything else.
func TestInstallKeepsTheLicenceBesideTheModule(t *testing.T) {
	m, _, _ := neuerManager(t)
	text := []byte("plugin.wasm contains the Go runtime.\n")
	einspielen(t, m, archiveFile(t, func() Manifest {
		g := goodManifest()
		g.ID = "lizenz"
		return g
	}(), map[string][]byte{ModuleName: echoModule(t), LicenseName: text}))

	got, err := os.ReadFile(filepath.Join(m.root(), "lizenz", LicenseName))
	if err != nil {
		t.Fatalf("the licence was not written: %v", err)
	}
	if !bytes.Equal(got, text) {
		t.Errorf("written licence = %q, want %q", got, text)
	}
	if path := m.AssetPath("lizenz", "../"+LicenseName); path != "" {
		t.Errorf("the licence is reachable as an asset: %s", path)
	}

	// A new version without a licence must not keep the old one lying there.
	einspielen(t, m, archiveFile(t, func() Manifest {
		g := goodManifest()
		g.ID = "lizenz"
		g.Version = "1.0.1"
		return g
	}(), map[string][]byte{ModuleName: echoModule(t)}))
	if _, err := os.Stat(filepath.Join(m.root(), "lizenz", LicenseName)); !os.IsNotExist(err) {
		t.Errorf("the previous version's licence stayed behind: %v", err)
	}

	if err := m.Remove(context.Background(), "lizenz"); err != nil {
		t.Fatal(err)
	}
}
