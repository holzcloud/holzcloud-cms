// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package tmplmgr

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/tmplspec"
)

const shippedThemes = "../../cmd/holzcloud/templates/public"

// fontLicences maps the name prefix of a font file to the licence text that
// has to lie beside it. The SIL Open Font License asks for its text with every
// copy of the font, and a theme travels alone as an archive, so each theme
// carries it itself.
var fontLicences = map[string]string{
	"manrope-":        "OFL-Manrope.txt",
	"jetbrains-mono-": "OFL-JetBrainsMono.txt",
}

var fontExts = map[string]bool{".woff": true, ".woff2": true, ".ttf": true}

func TestEveryShippedFontHasItsLicenceBesideIt(t *testing.T) {
	themes, err := os.ReadDir(shippedThemes)
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, theme := range themes {
		dir := filepath.Join(shippedThemes, theme.Name(), "fonts")
		fonts, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, f := range fonts {
			if !fontExts[strings.ToLower(filepath.Ext(f.Name()))] {
				continue
			}
			licence := ""
			for prefix, name := range fontLicences {
				if strings.HasPrefix(f.Name(), prefix) {
					licence = name
				}
			}
			if licence == "" {
				t.Errorf("%s/fonts/%s: add its licence text beside it and a line here", theme.Name(), f.Name())
				continue
			}
			if _, err := os.Stat(filepath.Join(dir, licence)); err != nil {
				t.Errorf("%s/fonts/%s has no %s beside it", theme.Name(), f.Name(), licence)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("no shipped font found; the path of this test is wrong")
	}
}

func TestAShippedThemeArchiveKeepsItsFontLicence(t *testing.T) {
	for _, name := range []string{"holzcloud", "weide", "rudel"} {
		t.Run(name, func(t *testing.T) {
			src := filepath.Join(shippedThemes, name)
			var buf bytes.Buffer
			zw := zip.NewWriter(&buf)
			err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
				if err != nil || !d.Type().IsRegular() {
					return err
				}
				rel, err := filepath.Rel(src, p)
				if err != nil {
					return err
				}
				w, err := zw.Create(filepath.ToSlash(rel))
				if err != nil {
					return err
				}
				data, err := os.ReadFile(p)
				if err != nil {
					return err
				}
				_, err = w.Write(data)
				return err
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := zw.Close(); err != nil {
				t.Fatal(err)
			}

			dest := filepath.Join(t.TempDir(), "theme")
			r := bytes.NewReader(buf.Bytes())
			if err := ExtractTemplate(r, int64(r.Len()), dest, 10<<20, os.DirFS(filepath.Join(shippedThemes, "default"))); err != nil {
				t.Fatal(err)
			}

			licences, err := filepath.Glob(filepath.Join(src, "fonts", "OFL-*.txt"))
			if err != nil || len(licences) == 0 {
				t.Fatalf("theme %s has no OFL-*.txt (%v)", name, err)
			}
			for _, l := range licences {
				want, err := os.ReadFile(l)
				if err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(filepath.Join(dest, "fonts", filepath.Base(l)))
				if err != nil {
					t.Fatalf("the archive did not keep %s: %v", filepath.Base(l), err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("%s changed on its way through the archive", filepath.Base(l))
				}
			}
		})
	}
}

func TestTheSpecificationListsEveryAllowedExtension(t *testing.T) {
	spec := tmplspec.Markdown()
	for ext := range allowedExtensions {
		if !strings.Contains(spec, "`"+ext+"`") {
			t.Errorf("TEMPLATE-SPEC.md does not list %s among the allowed file types", ext)
		}
	}
}
