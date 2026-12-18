// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package tmplmgr

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// ExternalRef is one external subresource reference found in a template.
type ExternalRef struct {
	File string // path relative to the template root
	What string // where it was found, e.g. `img src` or `@import`
	URL  string
}

func (e ExternalRef) String() string {
	return fmt.Sprintf("%s: %s references %s", e.File, e.What, e.URL)
}

// summarizeRefs renders the first few references for an error message, so the
// admin sees what to fix without a wall of text.
func summarizeRefs(refs []ExternalRef) string {
	const max = 3
	parts := make([]string, 0, max)
	for i, ref := range refs {
		if i == max {
			parts = append(parts, fmt.Sprintf("and %d more", len(refs)-max))
			break
		}
		parts = append(parts, ref.String())
	}
	return strings.Join(parts, "; ")
}

// subresourceAttrs lists, per element, the attributes whose value makes the
// browser fetch something. A plain <a href> is missing on purpose: an outbound
// hyperlink is content, not a subresource, and stays allowed.
var subresourceAttrs = map[string][]string{
	"img":    {"src", "srcset"},
	"script": {"src"},
	"source": {"src", "srcset"},
	"iframe": {"src"},
	"frame":  {"src"},
	"embed":  {"src"},
	"object": {"data"},
	"video":  {"src", "poster"},
	"audio":  {"src"},
	"track":  {"src"},
	"input":  {"src"},
	"use":    {"href", "xlink:href"},
	"image":  {"href", "xlink:href"},
}

// fetchingLinkRels are the <link rel> tokens that cause a fetch. Other rel
// values — canonical, alternate, author, license, next, prev — are metadata and
// may legitimately point at another origin. The attribute is a space-separated
// list, so one fetching token is enough: "alternate stylesheet" and
// "stylesheet preload" fetch just like "stylesheet".
var fetchingLinkRels = map[string]bool{
	"stylesheet":       true,
	"preload":          true,
	"modulepreload":    true,
	"prefetch":         true,
	"preconnect":       true,
	"dns-prefetch":     true,
	"prerender":        true,
	"icon":             true,
	"apple-touch-icon": true,
	"manifest":         true,
	"mask-icon":        true,
}

var (
	cssURLPattern    = regexp.MustCompile(`(?i)url\(\s*['"]?([^'")]+)`)
	cssImportPattern = regexp.MustCompile(`(?i)@import\s+(?:url\(\s*)?['"]([^'"]+)`)

	// The CSS functions that take a plain string and fetch it. url() has its own
	// pattern above and image-set() may hold url() or strings, both are read.
	// The leading group keeps font-src( or data-image( from counting.
	cssStringFetchPattern = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_-])(?:-webkit-)?(?:image-set|image|src)\(`)
)

// CheckNoExternalRefs walks an extracted template and reports every external
// subresource it references.
//
// Nothing may be loaded from a third party at runtime. The CSP
// already blocks such a request in the browser, but blocking it there only
// produces a silently broken page; refusing the upload tells the admin what is
// wrong while they can still fix it.
func CheckNoExternalRefs(dir string) []ExternalRef {
	var refs []ExternalRef

	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		content, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		rel, relErr := filepath.Rel(dir, path)
		if relErr != nil {
			rel = d.Name()
		}
		rel = filepath.ToSlash(rel)

		switch strings.ToLower(filepath.Ext(path)) {
		case ".html", ".htm":
			refs = append(refs, scanHTML(rel, string(content))...)
		case ".css":
			refs = append(refs, scanCSS(rel, "stylesheet", string(content))...)
		case ".svg":
			// An SVG can pull in an external image or stylesheet just like HTML.
			refs = append(refs, scanHTML(rel, string(content))...)
		}
		return nil
	})

	return refs
}

// CheckExternalRefs scans one markup document for external subresources.
//
// It exists so the media upload can apply the same rule to an SVG: an SVG is
// markup and can pull a stylesheet or an image from another server exactly like
// HTML. The scanner already handled .svg for template archives, but nothing
// outside the archive path ever called it.
func CheckExternalRefs(name, content string) []ExternalRef {
	refs := scanHTML(name, content)
	// A <style> block inside an SVG can carry a url() or an @import.
	return append(refs, scanCSS(name, "stylesheet", content)...)
}

// scanHTML parses a document and collects external subresource references.
// Template actions ({{...}}) survive as literal attribute text, which is fine:
// a value containing an action is not a fixed external URL.
func scanHTML(file, content string) []ExternalRef {
	doc, err := html.Parse(strings.NewReader(content))
	if err != nil {
		return nil
	}

	var refs []ExternalRef
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			refs = append(refs, scanElement(file, n)...)
		}
		if n.Type == html.ElementNode && localName(n) == "style" && n.FirstChild != nil {
			refs = append(refs, scanCSS(file, "<style>", n.FirstChild.Data)...)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return refs
}

// localName is an element's name without a namespace prefix, lowercased. The
// HTML parser keeps the prefix of an unknown element in its name, so
// <svg:script> or <x:image> reads "svg:script" and "x:image", and a comparison
// with "script" or "image" would pass it by. Every place that decides by element
// name compares this instead; messages keep the name as the author wrote it.
func localName(n *html.Node) string {
	name := n.Data
	if i := strings.LastIndexByte(name, ':'); i >= 0 {
		name = name[i+1:]
	}
	return strings.ToLower(name)
}

// scanElement checks one element's fetching attributes.
func scanElement(file string, n *html.Node) []ExternalRef {
	var refs []ExternalRef
	name := localName(n)

	// checkURL judges one address, checkSet every candidate of a srcset-style value.
	checkURL := func(what, candidate string) {
		if isExternalURL(candidate) {
			refs = append(refs, ExternalRef{File: file, What: what, URL: candidate})
		}
	}
	checkSet := func(what, value string) {
		for _, candidate := range splitSrcset(value) {
			checkURL(what, candidate)
		}
	}

	for _, attr := range n.Attr {
		key := strings.ToLower(attr.Key)

		// Inline style attributes can carry url(...).
		if key == "style" {
			refs = append(refs, scanCSS(file, `style=""`, attr.Val)...)
			continue
		}

		// The legacy background attribute (body, table, td, th) fetches an image
		// on any element a browser still honours it on, so no element list.
		if key == "background" {
			checkURL(n.Data+" background", attr.Val)
			continue
		}

		switch name {
		case "link":
			switch key {
			case "href":
				if linkFetches(attrValue(n, "rel")) {
					checkSet("link href", attr.Val)
				}
			case "imagesrcset":
				// The responsive twin of a preloaded image: fetched like a srcset.
				checkSet("link imagesrcset", attr.Val)
			}
			continue
		case "base":
			// A <base href> to another origin turns every relative address of the
			// page into an external one.
			if key == "href" {
				checkURL("base href", attr.Val)
			}
			continue
		}

		for _, want := range subresourceAttrs[name] {
			if key == want {
				checkSet(n.Data+" "+key, attr.Val)
			}
		}
	}

	// <meta http-equiv="refresh" content="5;url=…"> sends the visitor to the
	// address. It is not a subresource, so the CSP does not stop it.
	if name == "meta" && strings.EqualFold(strings.TrimSpace(attrValue(n, "http-equiv")), "refresh") {
		if target, ok := metaRefreshTarget(attrValue(n, "content")); ok {
			checkURL("meta refresh", target)
		}
	}
	return refs
}

// linkFetches reports whether a <link rel> value makes the browser fetch.
// rel is a list of tokens separated by ASCII whitespace; one token is enough.
func linkFetches(rel string) bool {
	for _, token := range strings.Fields(strings.ToLower(rel)) {
		if fetchingLinkRels[token] {
			return true
		}
	}
	return false
}

// metaRefreshTarget reads the address out of a refresh header's content the way
// the HTML standard does: an optional delay (digits and a dot), optional white
// space, one optional ";" or ",", optional white space, then the address,
// optionally introduced by "url=" in any case and optionally quoted. A value
// that is only a delay has no target and reports false.
func metaRefreshTarget(content string) (string, bool) {
	s := strings.TrimLeft(content, " \t\n\f\r")
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	if i == 0 {
		return "", false
	}
	s = strings.TrimLeft(s[i:], " \t\n\f\r")
	if s != "" && (s[0] == ';' || s[0] == ',') {
		s = strings.TrimLeft(s[1:], " \t\n\f\r")
	}
	if len(s) >= 3 && strings.EqualFold(s[:3], "url") {
		rest := strings.TrimLeft(s[3:], " \t\n\f\r")
		if rest != "" && rest[0] == '=' {
			s = strings.TrimLeft(rest[1:], " \t\n\f\r")
		}
	}
	if s != "" && (s[0] == '"' || s[0] == '\'') {
		quote := s[0]
		s = s[1:]
		if end := strings.IndexByte(s, quote); end >= 0 {
			s = s[:end]
		}
	}
	s = strings.TrimSpace(s)
	return s, s != ""
}

// scanCSS collects url(...) and @import targets, and the strings handed to the
// functions that fetch one (image-set(), image(), src()).
//
// It reads the text the way a browser tokenises it: comments are gone and
// escapes are decoded before anything is matched, so "u\72l(" is url( and
// "\2f \2f host" is "//host".
func scanCSS(file, what, content string) []ExternalRef {
	var refs []ExternalRef
	add := func(candidate string) {
		if candidate = strings.TrimSpace(candidate); isExternalURL(candidate) {
			refs = append(refs, ExternalRef{File: file, What: what, URL: candidate})
		}
	}

	content = decodeCSSEscapes(stripCSSComments(content))
	for _, pattern := range []*regexp.Regexp{cssURLPattern, cssImportPattern} {
		for _, m := range pattern.FindAllStringSubmatch(content, -1) {
			add(m[1])
		}
	}
	for _, loc := range cssStringFetchPattern.FindAllStringIndex(content, -1) {
		for _, str := range cssStringsInCall(content[loc[1]:]) {
			add(str)
		}
	}
	return refs
}

// stripCSSComments removes /* … */ comments that stand outside a quoted string.
// A comment is replaced by nothing, as a browser's tokeniser drops it, so
// "url(/* x */"a")" reads as url("a"). An unterminated comment runs to the end.
func stripCSSComments(s string) string {
	var b strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			b.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
			b.WriteByte(c)
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return b.String()
			}
			i += 2 + end + 1
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// decodeCSSEscapes resolves CSS escapes: a backslash with one to six hex digits
// and one optional white-space character is that code point (zero, a surrogate
// or anything above U+10FFFF is U+FFFD); a backslash before a newline is
// removed; a backslash before any other character is that character.
func decodeCSSEscapes(s string) string {
	if !strings.Contains(s, "\\") {
		return s
	}
	var b strings.Builder
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		if rs[i] != '\\' {
			b.WriteRune(rs[i])
			continue
		}
		i++
		if i >= len(rs) {
			break
		}
		if isHexRune(rs[i]) {
			n, digits := 0, 0
			for i < len(rs) && digits < 6 && isHexRune(rs[i]) {
				n = n*16 + hexValue(rs[i])
				i++
				digits++
			}
			if n == 0 || n > 0x10FFFF || (n >= 0xD800 && n <= 0xDFFF) {
				n = 0xFFFD
			}
			b.WriteRune(rune(n))
			// One white-space character ends the escape and belongs to it.
			if i < len(rs) {
				switch rs[i] {
				case ' ', '\t', '\n', '\f':
				case '\r':
					if i+1 < len(rs) && rs[i+1] == '\n' {
						i++
					}
				default:
					i--
				}
			}
			continue
		}
		switch rs[i] {
		case '\n', '\f':
			// An escaped newline is a line continuation: nothing.
		case '\r':
			if i+1 < len(rs) && rs[i+1] == '\n' {
				i++
			}
		default:
			b.WriteRune(rs[i])
		}
	}
	return b.String()
}

func isHexRune(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'
}

func hexValue(r rune) int {
	switch {
	case r >= 'a':
		return int(r-'a') + 10
	case r >= 'A':
		return int(r-'A') + 10
	}
	return int(r - '0')
}

// cssStringsInCall returns every quoted string between the opening parenthesis
// of a call (already consumed, s starts after it) and its matching closing one.
func cssStringsInCall(s string) []string {
	var out []string
	depth := 1
	for i := 0; i < len(s) && depth > 0; i++ {
		switch c := s[i]; c {
		case '(':
			depth++
		case ')':
			depth--
		case '"', '\'':
			j := i + 1
			for j < len(s) && s[j] != c {
				if s[j] == '\\' {
					j++
				}
				j++
			}
			if j > len(s) {
				j = len(s)
			}
			out = append(out, s[i+1:j])
			i = j
		}
	}
	return out
}

// splitSrcset yields the URLs of a srcset-style value; a plain value yields itself.
func splitSrcset(value string) []string {
	if !strings.Contains(value, ",") {
		return []string{value}
	}
	var out []string
	for _, part := range strings.Split(value, ",") {
		if fields := strings.Fields(strings.TrimSpace(part)); len(fields) > 0 {
			out = append(out, fields[0])
		}
	}
	return out
}

// attrValue returns an element's attribute value, or "" when absent.
func attrValue(n *html.Node, key string) string {
	for _, attr := range n.Attr {
		if strings.EqualFold(attr.Key, key) {
			return attr.Val
		}
	}
	return ""
}

// normaliseURL turns a value into the string a browser resolves, so the checks
// below see what the browser sees. The rules are the ones internal/localpath
// documents: tab, line feed and carriage return are removed from a URL wherever
// they stand; leading and trailing control characters and spaces are trimmed;
// and a backslash is read as a slash, which makes "/\host" and "\\host" the same
// thing as "//host".
func normaliseURL(raw string) string {
	var b strings.Builder
	for _, r := range raw {
		switch r {
		case '\t', '\n', '\r':
			continue
		case '\\':
			r = '/'
		}
		b.WriteRune(r)
	}
	return strings.TrimFunc(b.String(), func(r rune) bool { return r <= ' ' })
}

// isExternalURL reports whether a subresource URL would leave this origin.
//
// Relative and root-relative paths are fine. So are data: URIs — they carry
// their bytes inline and cause no request. A scheme or a protocol-relative
// "//host" prefix means another origin.
func isExternalURL(raw string) bool {
	u := normaliseURL(raw)
	// A value built by the template is not a fixed external reference, but only
	// from the action on: whatever stands before the first "{{" is fixed text and
	// is judged like any other value, so a scheme and host written out before an
	// action ("https://evil.example/x.png?v={{.Site.Name}}") do not hide.
	if i := strings.Index(u, "{{"); i >= 0 {
		u = u[:i]
	}
	if u == "" || strings.HasPrefix(u, "#") {
		return false
	}
	if strings.HasPrefix(u, "//") {
		return true
	}
	lower := strings.ToLower(u)
	if strings.HasPrefix(lower, "data:") {
		return false
	}
	// A scheme appears before any /, ? or #.
	for i := 0; i < len(lower); i++ {
		switch lower[i] {
		case ':':
			return true
		case '/', '?', '#':
			return false
		}
	}
	return false
}
