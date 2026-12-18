// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package page

import (
	"strings"

	"golang.org/x/net/html"
)

// SearchRev is the version of the rules that turn a page into its search text.
// Store.CreatePage and Store.UpdatePage write it beside the text, and
// Store.BackfillSearch rewrites every page that carries a lower one, so
// raising it after a change to VisibleText re-indexes the whole site.
const SearchRev = 1

// A tag whose content a visitor never reads. The tokenizer hands the content of
// most of them over as one text token; the name is what ends the skip.
var invisibleContent = map[string]bool{
	"script": true, "style": true, "template": true, "noscript": true,
	"textarea": true, "iframe": true, "head": true, "title": true,
}

// Phrasing elements that sit inside a word's neighbourhood: "house<em>boat</em>"
// is one word on screen, so these do not separate the text around them.
var inlineElements = map[string]bool{
	"a": true, "abbr": true, "b": true, "bdi": true, "bdo": true, "cite": true,
	"code": true, "data": true, "dfn": true, "em": true, "i": true, "kbd": true,
	"mark": true, "q": true, "s": true, "samp": true, "small": true, "span": true,
	"strong": true, "sub": true, "sup": true, "time": true, "u": true, "var": true,
}

// Elements that have no end tag, so a hidden attribute on one hides nothing
// after it.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true,
	"img": true, "input": true, "link": true, "meta": true, "source": true,
	"track": true, "wbr": true,
}

// VisibleText returns the words a visitor reads in the HTML of a page, as one
// line of single-spaced text.
//
// What it leaves out is what the sanitiser lets through but the browser does
// not show: comments, the content of script, style and the other elements of
// invisibleContent, every attribute value, and an element that carries the
// hidden attribute together with what stands inside it. Entities are decoded.
// A CMS marker is dropped, because it is resolved into something else when the
// page is served, with one exception: the value marker [[wert:key]] stays as it
// stands, as it does in an excerpt, because the public search resolves it when
// it shows a hit.
func VisibleText(src string) string {
	z := html.NewTokenizer(strings.NewReader(src))
	var b strings.Builder

	// skip is the name of the element whose content is not visible, depth how
	// many of its own name are open inside it, so an inner end tag does not end
	// the skip early.
	skip, depth := "", 0

	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			n := string(name)
			hidden := false
			for hasAttr {
				var key []byte
				key, _, hasAttr = z.TagAttr()
				if string(key) == "hidden" {
					hidden = true
				}
			}
			if skip != "" {
				if n == skip && tt == html.StartTagToken {
					depth++
				}
				continue
			}
			if !inlineElements[n] {
				b.WriteByte(' ')
			}
			// The tokenizer hands the body of a raw-text element over as text
			// even after a self-closing "<script/>", and a browser reads that
			// slash as nothing, so such an element opens its skip all the same.
			if invisibleContent[n] || (hidden && tt == html.StartTagToken && !voidElements[n]) {
				skip, depth = n, 0
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			n := string(name)
			if skip != "" {
				if n == skip {
					if depth == 0 {
						skip = ""
						b.WriteByte(' ')
					} else {
						depth--
					}
				}
				continue
			}
			if !inlineElements[n] {
				b.WriteByte(' ')
			}
		case html.TextToken:
			if skip == "" {
				b.Write(z.Text())
			}
		}
	}

	text := cmsMarker.ReplaceAllStringFunc(b.String(), func(m string) string {
		if valueMarker.MatchString(m) {
			return m
		}
		return " "
	})
	return strings.Join(strings.Fields(text), " ")
}

// searchText is what a page's search_text column holds: the visible text of
// its rendered HTML. A caller that hands over Markdown and no HTML still gets a
// searchable page, rendered here; a render error falls back to the Markdown
// itself, because a save never fails over the index.
func searchText(markdown, htmlSrc string) string {
	if strings.TrimSpace(htmlSrc) != "" {
		return VisibleText(htmlSrc)
	}
	rendered, err := RenderMarkdown(markdown)
	if err != nil {
		return VisibleText(markdown)
	}
	return VisibleText(rendered)
}
