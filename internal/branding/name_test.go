// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package branding

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// A fork has to call itself something else (TRADEMARKS.md), and it does that by
// changing one constant, ProductName. That only holds while nobody writes the
// name into the program a second time, and these tests say when somebody has.
// Comments may go on naming the program in prose.

const repo = "../.."

func TestTheNameIsNoLiteralInTheGoSource(t *testing.T) {
	self := filepath.Join(repo, "internal", "branding", "branding.go")
	read := 0
	for _, root := range []string{"cmd", "internal", "tools"} {
		err := filepath.WalkDir(filepath.Join(repo, root), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if d.Name() == "testdata" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || path == self {
				return nil
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			read++
			ast.Inspect(file, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				value, err := strconv.Unquote(lit.Value)
				if err == nil && strings.Contains(value, ProductName) {
					t.Errorf("%s writes the product name out; use branding.ProductName", fset.Position(lit.Pos()))
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if read == 0 {
		t.Fatal("no Go file was read, so this test checks nothing")
	}
}

func TestTheNameIsNoLiteralInTheAdminTemplates(t *testing.T) {
	comments := regexp.MustCompile(`(?s)\{\{-?\s*/\*.*?\*/\s*-?\}\}|<!--.*?-->`)
	for path, content := range filesIn(t, "cmd/holzcloud/templates/admin/*.html") {
		if strings.Contains(comments.ReplaceAllString(content, ""), ProductName) {
			t.Errorf("%s writes the product name out; use {{productName}}", path)
		}
	}
}

// The catalogues hold the sentences with %s where the name belongs.
func TestTheNameIsNoLiteralInTheCatalogues(t *testing.T) {
	for path, content := range filesIn(t, "internal/i18n/locales/*.json") {
		for i, line := range strings.Split(content, "\n") {
			if strings.Contains(line, ProductName) {
				t.Errorf("%s:%d writes the product name out; use %%s and pass branding.ProductName", path, i+1)
			}
		}
	}
}

// filesIn reads the files matching a pattern below the repository root, and
// fails when there are none.
func filesIn(t *testing.T, pattern string) map[string]string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(repo, filepath.FromSlash(pattern)))
	if err != nil || len(paths) == 0 {
		t.Fatalf("%s matched nothing: %v", pattern, err)
	}
	files := map[string]string{}
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files[path] = string(b)
	}
	return files
}
