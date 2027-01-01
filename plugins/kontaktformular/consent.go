// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// The consent sentence is written by an editor and stands inside the public
// form, beside the tick box. It may carry a link to the privacy page and some
// emphasis, and nothing that reaches beyond itself: no form control, no style,
// no closing tag of the form around it.
//
// So the output is not the input with things taken out. It is built anew: text
// is escaped, and a tag is written only from the short list below, in its plain
// form. What is not understood does not get through.

// consentSentence is a stored sentence as it may stand in a page: cut to the
// length limit first, filtered after, and "" when nothing readable is left.
func consentSentence(raw string) string {
	out := filterConsent(clip(raw, maxConsent))
	if strings.TrimSpace(out) == "" {
		return ""
	}
	return out
}

// textEscaper leaves quotes and apostrophes alone: the sentence is stored with
// each message and shown as plain text on the Privacy screen, where
// "J&#39;accepte" would be no sentence at all.
var textEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// filterConsent keeps links, b, strong, i, em and br. Every other element loses
// its tags and keeps its text; script and style lose their content too. The
// result is always balanced, and filtering it again changes nothing.
func filterConsent(raw string) string {
	var out strings.Builder
	var open []string
	start := 0 // of the text not yet written
	text := func(end int) {
		out.WriteString(textEscaper.Replace(html.UnescapeString(raw[start:end])))
	}
	closeFrom := func(k int) {
		for i := len(open) - 1; i >= k; i-- {
			out.WriteString("</" + open[i] + ">")
		}
		open = open[:k]
	}

	for i := 0; i < len(raw); {
		t, ok := readTag(raw, i)
		if !ok {
			i++
			continue
		}
		text(i)
		i = t.end
		if !t.closing && (t.name == "script" || t.name == "style") {
			i = afterClosing(raw, i, t.name)
		}
		start = i

		switch t.name {
		case "br":
			if !t.closing {
				out.WriteString("<br>")
			}
		case "a", "b", "strong", "i", "em":
			if t.closing {
				// Whatever was opened inside is closed first; a closing tag
				// with nothing to close is dropped.
				for k := len(open) - 1; k >= 0; k-- {
					if open[k] == t.name {
						closeFrom(k)
						break
					}
				}
				continue
			}
			if t.name != "a" {
				out.WriteString("<" + t.name + ">")
			} else {
				target, ok := linkTarget(t.href)
				if !t.hasHref || !ok || slices.Contains(open, "a") {
					continue
				}
				out.WriteString(`<a href="` + html.EscapeString(target) + `">`)
			}
			open = append(open, t.name)
		}
	}
	text(len(raw))
	closeFrom(0)
	return out.String()
}

// tag is one piece of markup found in the sentence. A comment or a declaration
// has no name and is dropped like any unknown element.
type tag struct {
	name    string
	closing bool
	href    string // as written, entities and all
	hasHref bool
	end     int // the byte after it
}

// readTag reads the markup that starts at raw[i]. A "<" that starts none, and a
// tag that is cut off before its ">", is not markup: it stays text.
//
// The attributes are read one after the other, so that an href standing inside
// another attribute's value is not taken for one.
func readTag(raw string, i int) (tag, bool) {
	rest := raw[i:]
	if len(rest) < 2 || rest[0] != '<' {
		return tag{}, false
	}
	switch {
	case strings.HasPrefix(rest, "<!--"):
		if k := strings.Index(rest[2:], "-->"); k >= 0 {
			return tag{end: i + 2 + k + 3}, true
		}
		return tag{end: len(raw)}, true
	case rest[1] == '!' || rest[1] == '?':
		if k := strings.IndexByte(rest, '>'); k >= 0 {
			return tag{end: i + k + 1}, true
		}
		return tag{end: len(raw)}, true
	}

	var t tag
	j := i + 1
	if raw[j] == '/' {
		t.closing = true
		j++
	}
	if j >= len(raw) || !isLetter(raw[j]) {
		return tag{}, false
	}
	// until moves j to the next space, "/", ">" or byte of also.
	until := func(also string) {
		for j < len(raw) && !isSpace(raw[j]) && raw[j] != '/' && raw[j] != '>' &&
			strings.IndexByte(also, raw[j]) < 0 {
			j++
		}
	}
	space := func() {
		for j < len(raw) && isSpace(raw[j]) {
			j++
		}
	}

	from := j
	until("")
	t.name = strings.ToLower(raw[from:j])

	for {
		for j < len(raw) && (isSpace(raw[j]) || raw[j] == '/') {
			j++
		}
		if j >= len(raw) {
			return tag{}, false
		}
		if raw[j] == '>' {
			t.end = j + 1
			return t, true
		}
		from = j
		j++ // the first byte belongs to the name, whatever it is
		until("=")
		name := strings.ToLower(raw[from:j])
		space()
		value := ""
		if j < len(raw) && raw[j] == '=' {
			j++
			space()
			if j < len(raw) && (raw[j] == '"' || raw[j] == '\'') {
				k := strings.IndexByte(raw[j+1:], raw[j])
				if k < 0 {
					return tag{}, false
				}
				value = raw[j+1 : j+1+k]
				j += k + 2
			} else {
				from = j
				for j < len(raw) && !isSpace(raw[j]) && raw[j] != '>' {
					j++
				}
				value = raw[from:j]
			}
		}
		// The first one counts, as in a browser.
		if name == "href" && !t.hasHref {
			t.href, t.hasHref = value, true
		}
	}
}

// afterClosing skips the content of an element that is not text, to the byte
// after its closing tag, or to the end when there is none.
func afterClosing(raw string, i int, name string) int {
	for ; i < len(raw); i++ {
		if t, ok := readTag(raw, i); ok && t.closing && t.name == name {
			return t.end
		}
	}
	return len(raw)
}

// attrReference is a character reference in an attribute value. A name without
// its semicolon is left as it is, as a browser does in an address:
// "?a=1&section=2" is not a paragraph sign.
var attrReference = regexp.MustCompile(`&(#[0-9]+;?|#[xX][0-9a-fA-F]+;?|[a-zA-Z][a-zA-Z0-9]*;)`)

// linkTarget decodes an href and says whether a link may point there. What is
// checked is exactly what is written back, so the browser reads nothing else.
func linkTarget(raw string) (string, bool) {
	target := strings.TrimSpace(attrReference.ReplaceAllStringFunc(raw, html.UnescapeString))
	if strings.ContainsFunc(target, unicode.IsControl) {
		return "", false
	}
	u, err := url.Parse(target)
	if err != nil {
		return "", false
	}
	switch u.Scheme {
	case "", "http", "https", "mailto", "tel":
		return target, true
	}
	return "", false
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\f' || c == '\r'
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
