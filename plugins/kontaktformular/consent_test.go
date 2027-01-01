// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"
)

// The consent sentence stands inside the public form, written by an editor. It
// may carry links and simple formatting and nothing else.
func TestTheConsentSentenceKeepsLinksAndSimpleFormattingOnly(t *testing.T) {
	cases := []struct{ name, in, want string }{
		// --- what is kept as written
		{"plain French", "J'accepte que mes données soient enregistrées.",
			"J'accepte que mes données soient enregistrées."},
		{"double quotes", `Ich habe "Datenschutz" gelesen.`, `Ich habe "Datenschutz" gelesen.`},
		{"relative link", `Siehe <a href="/datenschutz">Datenschutz</a>.`,
			`Siehe <a href="/datenschutz">Datenschutz</a>.`},
		{"https with a query", `<a href="https://example.test/p?a=1&amp;b=2">p</a>`,
			`<a href="https://example.test/p?a=1&amp;b=2">p</a>`},
		{"a raw ampersand that looks like an entity", `<a href="/p?a=1&section=2&copy=3">p</a>`,
			`<a href="/p?a=1&amp;section=2&amp;copy=3">p</a>`},
		{"mail", `<a href="mailto:a@example.test">Mail</a>`, `<a href="mailto:a@example.test">Mail</a>`},
		{"telephone", `<a href="tel:+41790000000">Tel</a>`, `<a href="tel:+41790000000">Tel</a>`},
		{"formatting", "<b>a</b> <strong>b</strong> <i>c</i> <em>d</em><br>e",
			"<b>a</b> <strong>b</strong> <i>c</i> <em>d</em><br>e"},
		{"self-closing break", "a<br/>b<br />c", "a<br>b<br>c"},

		// --- attributes
		{"other attributes on a link",
			`<a class="x" id=y style="position:fixed" onclick="a()" target="_blank" href="/d">d</a>`,
			`<a href="/d">d</a>`},
		{"attributes on formatting", `<b style="color:red" onmouseover=alert(1)>a</b>`, "<b>a</b>"},
		{"upper case and single quotes", `<A HREF='/d'>d</A>`, `<a href="/d">d</a>`},
		{"href inside another value", `<a title=' href="/other" ' href="/d">d</a>`, `<a href="/d">d</a>`},
		{"only an href inside another value", `<a title=' href="/d" '>d</a>`, "d"},
		{"an angle bracket inside a value", `<b title="x>y">a</b>`, "<b>a</b>"},

		// --- addresses
		{"script address", `<a href="javascript:alert(1)">x</a>`, "x"},
		{"upper case scheme", `<a href="JavaScript:alert(1)">x</a>`, "x"},
		{"padded scheme", `<a href="  javascript:alert(1) ">x</a>`, "x"},
		{"entity in the scheme", `<a href="&#106;avascript:alert(1)">x</a>`, "x"},
		{"numeric entity without semicolon", `<a href="&#106avascript:alert(1)">x</a>`, "x"},
		{"named entity for the colon", `<a href="javascript&colon;alert(1)">x</a>`, "x"},
		{"tab inside the scheme", "<a href=\"java\tscript:alert(1)\">x</a>", "x"},
		{"encoded line break inside the scheme", `<a href="java&#10;script:alert(1)">x</a>`, "x"},
		{"leading control character", "<a href=\"\x01javascript:alert(1)\">x</a>", "x"},
		{"data address", `<a href="data:text/html,x">x</a>`, "x"},
		{"another scheme", `<a href="ftp://example.test/">x</a>`, "x"},
		{"no address at all", `<a name="x">x</a>`, "x"},

		// --- other elements
		{"form controls", `<form action="https://example.test/"><input name=p><button>Go</button><label>L</label></form>`, "GoL"},
		{"containers", `<div><span>a</span></div><img src=x onerror=a()><svg><circle/></svg>`, "a"},
		{"frame and meta", `<iframe src="//example.test">f</iframe><meta http-equiv="refresh" content="0">`, "f"},
		{"script with its content", `a<script>alert("<b>")</script>b`, "ab"},
		{"style with its content", "a<STYLE type=text/css>form{display:none}</STYLE >b", "ab"},
		{"unclosed style", "a<style>body{display:none}", "a"},
		{"comment", "a<!-- <b>x</b> -->b", "ab"},
		{"unclosed comment", "a<!-- x", "a"},
		{"doctype", "<!DOCTYPE html>a", "a"},
		{"closing the form around it", "a</span></label></div></form>b", "ab"},

		// --- balance
		{"unclosed", "<b><i>x", "<b><i>x</i></b>"},
		{"wrongly nested", "<b><i>x</b>y</i>", "<b><i>x</i></b>y"},
		{"closing without opening", "x</b></a></br>", "x"},
		{"link inside a link", `<a href="/a">x<a href="/b">y</a>z</a>`, `<a href="/a">xy</a>z`},

		// --- text
		{"angle bracket and ampersand", "a < b & c", "a &lt; b &amp; c"},
		{"already escaped", "a &lt;b&gt; c &amp;amp;", "a &lt;b&gt; c &amp;amp;"},
		{"cut off tag", "<b", "&lt;b"},
		{"cut off link", `<a href="/x`, `&lt;a href="/x`},
		{"empty", "", ""},
		{"only removed elements", `<img src=x>`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := filterConsent(c.in)
			if got != c.want {
				t.Errorf("filterConsent(%q)\n got %q\nwant %q", c.in, got, c.want)
			}
			if again := filterConsent(got); again != got {
				t.Errorf("not stable: %q became %q", got, again)
			}
		})
	}
}

// Wherever a sentence is cut, by the length limit or by hand, what comes out
// holds allowed elements only and closes what it opens.
func TestACutConsentSentenceStaysBalanced(t *testing.T) {
	const full = `a <b>b <a href="/d?x=1&amp;y=2" style="x">c</a> <script>d</script><div title="<i>">e</b> &amp; f`
	allowed := []string{"<b>", "</b>", "<i>", "</i>", "</a>", `<a href="/d?x=1&amp;y=2">`}
	for cut := range len(full) + 1 {
		got := filterConsent(full[:cut])
		rest := got
		for _, tag := range allowed {
			rest = strings.ReplaceAll(rest, tag, "")
		}
		if strings.ContainsAny(rest, "<>") {
			t.Errorf("cut at %d: markup beyond the allowed elements: %q", cut, got)
		}
		for _, name := range []string{"a", "b", "i"} {
			open := strings.Count(got, "<"+name+">") + strings.Count(got, "<"+name+" ")
			if open != strings.Count(got, "</"+name+">") {
				t.Errorf("cut at %d: <%s> is not balanced: %q", cut, name, got)
			}
		}
		if again := filterConsent(got); again != got {
			t.Errorf("cut at %d: not stable: %q became %q", cut, got, again)
		}
	}
}

// A stored sentence is cut to the limit before it is filtered, so the cut can
// not leave an element open, and a sentence with nothing readable is none.
func TestAStoredSentenceIsCutThenFiltered(t *testing.T) {
	long := "<b>" + strings.Repeat("x", maxConsent) + "</b>"
	if got, want := consentSentence(long), "<b>"+strings.Repeat("x", maxConsent-3)+"</b>"; got != want {
		t.Errorf("= %q, want %q", got, want)
	}
	for _, blank := range []string{"", "   ", "<img src=x>", "<script>a()</script> "} {
		if got := consentSentence(blank); got != "" {
			t.Errorf("consentSentence(%q) = %q, want none", blank, got)
		}
	}
}
