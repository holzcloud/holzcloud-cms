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
	license = "SPDX-License-" + "Identifier: AGPL-3.0-only"
)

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
func header(p, content string) (string, bool) {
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
	return strings.Contains(head, "SPDX-FileCopyrightText:") && strings.Contains(head, "SPDX-License-"+"Identifier:")
}

func main() {
	check := flag.Bool("check", false, "report missing headers without writing")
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
		if has(string(raw)) {
			continue
		}
		h, ok := header(p, string(raw))
		switch {
		case !ok:
			fmt.Printf("%s: unknown kind of file, decide it in tools/headers\n", p)
			failed++
		case *check:
			fmt.Printf("%s: no copyright header\n", p)
			failed++
		default:
			if err := os.WriteFile(p, []byte(insert(string(raw), h)), info.Mode().Perm()); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
		}
	}
	if failed > 0 {
		os.Exit(1)
	}
}
