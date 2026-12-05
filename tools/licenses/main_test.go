// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/branding"
)

func write(t *testing.T, dir, name, body string) {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLicenceFilesAreChosenByNamePrefixWithoutRegardToCase(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"LICENSE", "license.md", "Licence.txt", "COPYING", "NOTICE", "PATENTS", "authors", "README.md", "main.go", "LICENSE-3RD-PARTY.md"} {
		write(t, dir, n, "x")
	}
	// A directory with a licence-like name is not a licence file.
	if err := os.Mkdir(filepath.Join(dir, "LICENSES"), 0o755); err != nil {
		t.Fatal(err)
	}

	got, err := licenceFileNames(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"COPYING", "LICENSE", "LICENSE-3RD-PARTY.md", "Licence.txt", "NOTICE", "PATENTS", "authors", "license.md"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestAModuleWithOnlyANoticeIsRefusedByName(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "README", "hello")
	write(t, dir, "NOTICE", "Copyright somebody")

	_, err := licenceFilesOf(dir, "example.org/nolicence v1.0.0")
	if err == nil {
		t.Fatal("a module with no licence text was accepted")
	}
	if !strings.Contains(err.Error(), "example.org/nolicence v1.0.0") {
		t.Fatalf("the error does not name the module: %v", err)
	}
}

func TestRenderingKeepsEveryByteAndIsRepeatable(t *testing.T) {
	// No trailing newline, CRLF and a non-ASCII byte: nothing may be normalised.
	raw := "Line one\r\nLine two \xc2\xa9 without a newline"
	secs := []section{
		{title: "Module: example.org/a v1.2.3", files: []file{{name: "LICENSE", data: []byte(raw)}}},
		{title: "Module: example.org/b v0.1.0", replaced: "example.org/fork v0.1.1", files: []file{{name: "LICENSE", data: []byte("MIT\n")}}},
	}
	a, b := render(secs), render(secs)
	if !bytes.Equal(a, b) {
		t.Fatal("the same sections rendered to different bytes")
	}
	if !bytes.Contains(a, []byte(raw+"\n\n")) {
		t.Fatal("the file's bytes are not in the output unchanged, followed by one newline and one empty line")
	}
	if !bytes.HasSuffix(a, []byte("MIT\n\n")) || bytes.HasSuffix(a, []byte("MIT\n\n\n")) {
		t.Fatal("a file that ends in a newline got a second one before the empty line")
	}
	if !bytes.Contains(a, []byte(heavy+"\nModule: example.org/b v0.1.0\nReplaced by: example.org/fork v0.1.1\nFile: LICENSE\n"+light+"\n")) {
		t.Fatal("the section layout is not the documented one")
	}
}

func TestTwoDifferentCopiesOfOneOFLAreRefusedNamingBoth(t *testing.T) {
	root := t.TempDir()
	write(t, root, "one/fonts/OFL-Fam.txt", "Copyright A")
	write(t, root, "two/fonts/OFL-Fam.txt", "Copyright B")
	write(t, root, "one/fonts/fam.woff2", "x")

	_, err := fontSections(root)
	if err == nil {
		t.Fatal("divergent copies were accepted")
	}
	for _, want := range []string{filepath.Join("one", "fonts", "OFL-Fam.txt"), filepath.Join("two", "fonts", "OFL-Fam.txt")} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("the error does not name %s: %v", want, err)
		}
	}
}

func TestIdenticalCopiesBecomeOneSectionListingTheirThemes(t *testing.T) {
	root := t.TempDir()
	write(t, root, "zeta/fonts/OFL-Fam.txt", "Copyright A\n")
	write(t, root, "alpha/fonts/OFL-Fam.txt", "Copyright A\n")
	write(t, root, "alpha/fonts/OFL-Other.txt", "Copyright B\n")
	write(t, root, "plain/page.html", "<p>")

	secs, err := fontSections(root)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, s := range secs {
		titles = append(titles, s.title)
	}
	want := []string{
		"Font licence: OFL-Fam.txt (themes: alpha, zeta)",
		"Font licence: OFL-Other.txt (themes: alpha)",
	}
	if !reflect.DeepEqual(titles, want) {
		t.Fatalf("got %v\nwant %v", titles, want)
	}
}

func TestAFontWithoutItsLicenceIsRefused(t *testing.T) {
	root := t.TempDir()
	write(t, root, "theme/fonts/some.woff2", "x")

	_, err := fontSections(root)
	if err == nil {
		t.Fatal("a font without an OFL-*.txt was accepted")
	}
	if !strings.Contains(err.Error(), filepath.Join("theme", "fonts")) {
		t.Fatalf("the error does not name the directory: %v", err)
	}
}

func TestTheBrandLicenceIsItsOwnSectionUnchanged(t *testing.T) {
	root := t.TempDir()
	if _, err := brandSection(root); err == nil || !strings.Contains(err.Error(), "LicenseRef-holzcloud-Brand") {
		t.Fatalf("a missing brand licence was accepted or not named: %v", err)
	}

	text := "holzcloud Brand Licence\nline two without a newline"
	write(t, root, "LICENSES/LicenseRef-holzcloud-Brand.txt", text)
	sec, err := brandSection(root)
	if err != nil {
		t.Fatal(err)
	}
	if sec.title != "Name and mark of "+branding.ProductName+": LicenseRef-holzcloud-Brand" {
		t.Errorf("title = %q", sec.title)
	}
	if len(sec.files) != 1 || sec.files[0].name != "LicenseRef-holzcloud-Brand.txt" || string(sec.files[0].data) != text {
		t.Errorf("files = %+v", sec.files)
	}
}
