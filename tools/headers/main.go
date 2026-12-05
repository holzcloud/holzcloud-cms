// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

// Command headers puts the copyright header into every file that can carry one.
//
//	go run ./tools/headers          # add what is missing
//	go run ./tools/headers -check   # name what is missing and exit 1
//
// A file that cannot carry a comment, or must not (third-party files, byte
// fixtures, texts that are shown to visitors), is listed in exempt and covered
// by REUSE.toml instead. A kind of file this command does not know is an error,
// so that a new one is decided and not skipped.
//
// The files that carry the name and the mark are listed in brandFiles and get
// their own licence; the command writes and checks that too.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path"
	"strings"
)

const (
	copyright = "SPDX-FileCopyrightText: 2026 holzcloud.ch"
	// Split so that a license scanner does not read this line as a declaration.
	licenceTag = "SPDX-License-" + "Identifier:"

	agpl = "AGPL-3.0-only"
	// brandOnly is a file that is nothing but name and mark.
	brandOnly = "LicenseRef-holzcloud-Brand"
	// brandMixed is AGPL code or a screenshot with the mark inside it.
	brandMixed = agpl + " AND " + brandOnly
)

// brandFiles is the one place that says which files carry the name and the mark.
// TRADEMARKS.md (what a fork replaces) and REUSE.toml (the files that carry no
// header) have to follow it; the tests beside this file hold them to it.
var brandFiles = map[string]string{
	"docs/brand/holzcloud-mark.svg":                        brandOnly,
	"docs/brand/holzcloud-mark-indigo.svg":                 brandOnly,
	"docs/brand/holzcloud-tile.svg":                        brandOnly,
	"docs/brand/banner.png":                                brandOnly,
	"docs/brand/holzcloud-social.png":                      brandOnly,
	"docs/brand/src/banner.html":                           brandOnly,
	"docs/brand/src/social.html":                           brandOnly,
	"docs/brand/src/common.css":                            brandOnly,
	"cmd/holzcloud/assets/favicon.svg":                     brandOnly,
	"cmd/holzcloud/templates/admin/brand_mark.html":        brandOnly,
	"cmd/holzcloud/templates/public/holzcloud/favicon.svg": brandOnly,

	"cmd/holzcloud/templates/public/holzcloud/layout.html": brandMixed,
	"cmd/holzcloud/templates/public/holzcloud/home.html":   brandMixed,
	"cmd/holzcloud/templates/public/holzcloud/style.css":   brandMixed,

	// Screenshots of the admin show the mark in its top bar.
	"docs/screenshots/admin-pages.png":   brandMixed,
	"docs/screenshots/custom-fields.png": brandMixed,
	"docs/screenshots/design.png":        brandMixed,
	"docs/screenshots/editor.png":        brandMixed,
	"docs/screenshots/media-library.png": brandMixed,
	"docs/screenshots/privacy.png":       brandMixed,
	"docs/screenshots/shop-overview.png": brandMixed,
	"docs/screenshots/values.png":        brandMixed,
	"docs/screenshots/whats-new.png":     brandMixed,
}

// exempt reports whether a file is covered by REUSE.toml instead of a header.
func exempt(p string) bool {
	base := path.Base(p)
	switch path.Ext(base) {
	case ".json", ".sum", ".png", ".jpg", ".webp", ".woff2", ".wasm", ".zip", ".txt":
		return true
	}
	switch {
	// NOTICE is plain text with no comment form, like LICENSE.
	case base == "LICENSE", p == "NOTICE", strings.HasSuffix(base, ".LICENSE"), base == "htmx.min.js",
		p == "CHANGELOG.md", p == "REUSE.toml",
		// Handed out as text to be copied into a prompt or a theme.
		p == "internal/tmplspec/TEMPLATE-SPEC.md",
		strings.HasPrefix(p, "LICENSES/"),
		strings.HasPrefix(p, "internal/privacy/texts/"),
		strings.Contains("/"+p, "/testdata/") && path.Ext(base) != ".go":
		return true
	}
	return false
}

// header returns the header for a file, or false for an unknown kind.
func header(p, content, expr string) (string, bool) {
	license := licenceTag + " " + expr
	line := func(mark string) string { return mark + " " + copyright + "\n" + mark + " " + license + "\n" }
	block := func(open, end string) string { return open + "\n" + copyright + "\n" + license + "\n" + end + "\n" }
	base := path.Base(p)
	switch path.Ext(base) {
	case ".go", ".mod":
		return line("//") + "\n", true
	case ".sql":
		return line("--") + "\n", true
	case ".css":
		return block("/*", "*/"), true
	case ".html":
		// A Go template comment leaves nothing in the page that is served.
		if strings.Contains(content, "{{") {
			return "{{/*\n" + copyright + "\n" + license + "\n*/ -}}\n", true
		}
		return block("<!--", "-->"), true
	case ".md", ".svg":
		return block("<!--", "-->"), true
	case ".yml", ".yaml", ".sh", ".py", ".toml", ".service", ".timer", ".conf", ".example", ".gitignore", ".dockerignore":
		return line("#"), true
	}
	if strings.HasPrefix(base, "Dockerfile") {
		return line("#"), true
	}
	return "", false
}

// insert puts the header at the top, but after a line that has to stay first.
func insert(content, h string) string {
	for _, first := range []string{"#!", "# syntax=", "<?xml", "<!doctype", "<!DOCTYPE", "---\n"} {
		if !strings.HasPrefix(content, first) {
			continue
		}
		end := strings.Index(content, "\n")
		if first == "---\n" {
			// Front matter ends at the second marker.
			end = strings.Index(content[4:], "\n---\n") + 8
		}
		if end >= 0 {
			return content[:end+1] + h + content[end+1:]
		}
	}
	return h + content
}

// has reports whether both lines stand near the top.
func has(content string) bool {
	head := content[:min(len(content), 1500)]
	return strings.Contains(head, "SPDX-FileCopyrightText:") && strings.Contains(head, licenceTag)
}

// licenceSpan finds the expression of the first licence line near the top.
func licenceSpan(content string) (start, end int) {
	head := content[:min(len(content), 1500)]
	i := strings.Index(head, licenceTag)
	if i < 0 {
		return 0, 0
	}
	start = i + len(licenceTag)
	rest := content[start:]
	if n := strings.IndexByte(rest, '\n'); n >= 0 {
		rest = rest[:n]
	}
	// A header written as one line closes its comment behind the expression.
	for _, closer := range []string{"-->", "*/"} {
		rest, _, _ = strings.Cut(rest, closer)
	}
	start += len(rest) - len(strings.TrimLeft(rest, " \t"))
	return start, start + len(strings.TrimSpace(rest))
}

// review returns the content a file should have and what is wrong with the one
// it has. finding is empty for a file that is in order; content comes back
// unchanged where the command cannot put it right itself.
func review(p, content string) (fixed, finding string) {
	want, listed := brandFiles[p]
	if !listed {
		want = agpl
	}
	if has(content) {
		start, end := licenceSpan(content)
		switch got := content[start:end]; {
		case listed && got != want:
			return content[:start] + want + content[end:], "licence should be " + want
		case !listed && strings.Contains(got, brandOnly):
			return content, "carries " + brandOnly + " and is not listed in brandFiles"
		}
		return content, ""
	}
	h, ok := header(p, content, want)
	if !ok {
		return content, "unknown kind of file, decide it in tools/headers"
	}
	return insert(content, h), "no copyright header"
}

func main() {
	check := flag.Bool("check", false, "report missing or wrong headers without writing")
	flag.Parse()

	out, err := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		fmt.Fprintln(os.Stderr, "git ls-files:", err)
		os.Exit(1)
	}
	failed := 0
	for _, p := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		info, err := os.Lstat(p)
		if err != nil || !info.Mode().IsRegular() || exempt(p) {
			continue
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fixed, finding := review(p, string(raw))
		switch {
		case finding == "":
		case *check || fixed == string(raw):
			fmt.Printf("%s: %s\n", p, finding)
			failed++
		default:
			if err := os.WriteFile(p, []byte(fixed), info.Mode().Perm()); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	}
	if failed > 0 {
		os.Exit(1)
	}
}
