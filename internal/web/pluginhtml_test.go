// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package web

import (
	"strings"
	"testing"
)

// A plugin must get no script into the admin: it would run in the origin that
// holds the session cookie.
func TestAPluginScreenWithoutAScript(t *testing.T) {
	raw := `<p>Hallo</p><script>alert(1)</script><img src="x" onerror="alert(2)">` +
		`<a href="javascript:alert(3)">klick</a><iframe src="https://example.com"></iframe>`
	out := string(SanitizeAdminHTML(raw))

	for _, verboten := range []string{"<script", "onerror", "javascript:", "<iframe"} {
		if strings.Contains(out, verboten) {
			t.Errorf("%q survived the cleaning: %s", verboten, out)
		}
	}
	if !strings.Contains(out, "<p>Hallo</p>") {
		t.Errorf("the harmless part is gone: %s", out)
	}
}

// A settings screen consists of forms — those have to survive, or a plugin can
// offer nothing that can be operated.
func TestAPluginScreenKeepsItsForms(t *testing.T) {
	raw := `<form method="POST"><input type="hidden" name="aktion" value="speichern">` +
		`<label for="a">A</label><input type="text" id="a" name="a" value="1">` +
		`<select name="b"><option value="x" selected>X</option></select>` +
		`<textarea name="c" rows="3">Text</textarea>` +
		`<button type="submit">Speichern</button></form>`
	out := string(SanitizeAdminHTML(raw))

	for _, wanted := range []string{
		`<form`, `name="aktion"`, `value="speichern"`, `<label`, `<select`,
		`<option`, `selected`, `<textarea`, `<button`,
	} {
		if !strings.Contains(out, wanted) {
			t.Errorf("%q is missing after the cleaning: %s", wanted, out)
		}
	}
}

// A plugin's screen stands inside the host's markup — inside a disabled
// fieldset when it is read-only — so its tags must balance: an end tag it never
// opened is dropped, one it left open is closed.
func TestAPluginScreenCannotCloseTheHostsMarkup(t *testing.T) {
	out := string(SanitizeAdminHTML(`<p>a</p></fieldset></div><button name="los">Los</button><fieldset><p>offen`))
	if strings.Count(out, "</fieldset>") != strings.Count(out, "<fieldset") {
		t.Errorf("unbalanced fieldsets: %s", out)
	}
	if strings.Contains(out, "</div>") {
		t.Errorf("a stray </div> survived: %s", out)
	}
	if !strings.Contains(out, `<button name="los">Los</button>`) || !strings.Contains(out, "<p>offen</p>") {
		t.Errorf("the plugin's own markup is gone: %s", out)
	}
}

// The session key is put in by the host, into every form.
//
// Without it every button on every plugin screen answers 403: a plugin's form
// is an ordinary submit without a header.
func TestSchluesselKommtInJedesFormular(t *testing.T) {
	screen := SanitizeAdminHTML(
		`<form method="POST"><button type="submit">Eins</button></form>` +
			`<p>dazwischen</p>` +
			`<form method="POST" class="zwei"><button type="submit">Zwei</button></form>`)
	out := string(WithCSRFToken(screen, "geheim123"))

	if n := strings.Count(out, `name="gorilla.csrf.Token"`); n != 2 {
		t.Errorf("%d key fields, want 2: %s", n, out)
	}
	if !strings.Contains(out, `value="geheim123"`) {
		t.Errorf("the value is missing: %s", out)
	}
	// Directly behind the opening tag, or it stands outside the form and is not
	// sent along.
	if !strings.Contains(out, `<form method="POST"><input type="hidden" name="gorilla.csrf.Token"`) {
		t.Errorf("the field is not in the form: %s", out)
	}
}

// Without a form nothing changes, and without a key nothing either.
func TestSchluesselNurWoEinFormularIst(t *testing.T) {
	screen := SafeHTML(`<p>nur Text</p>`)
	if out := string(WithCSRFToken(screen, "geheim")); out != `<p>nur Text</p>` {
		t.Errorf("out = %q", out)
	}
	mitForm := SafeHTML(`<form method="POST"></form>`)
	if out := string(WithCSRFToken(mitForm, "")); out != `<form method="POST"></form>` {
		t.Errorf("something was substituted without a key: %q", out)
	}
}

// A plugin must not write itself a key — what it sends goes through the
// sanitiser, and the real one is added only afterwards.
func TestPluginKannKeinenSchluesselErfinden(t *testing.T) {
	raw := `<form method="POST"><input type="hidden" name="gorilla.csrf.Token" value="erfunden"></form>`
	out := string(WithCSRFToken(SanitizeAdminHTML(raw), "echt"))

	if strings.Contains(out, "erfunden") && !strings.Contains(out, "echt") {
		t.Errorf("only the invented key is there: %s", out)
	}
	if !strings.Contains(out, `value="echt"`) {
		t.Errorf("the real key is missing: %s", out)
	}
	// The real one stands in front: the first field of the same name wins on reading.
	echt := strings.Index(out, `value="echt"`)
	erfunden := strings.Index(out, `value="erfunden"`)
	if erfunden >= 0 && erfunden < echt {
		t.Errorf("the invented key stands before the real one: %s", out)
	}
}

// A plugin writes the link to a product as a root-relative path. On an admin
// host of its own that leads nowhere, so the host points it at the website.
func TestPluginScreenLinksPointAtTheWebsite(t *testing.T) {
	const base = "https://shop.example"
	raw := `<a href="/apfel">a</a>` +
		`<a href="/admin/x">b</a>` +
		`<a href="//evil.example/">c</a>` +
		`<a href="?">d</a>` +
		`<a href="/media/1/a.png">e</a>` +
		`<a href="/assets/admin.css">f</a>` +
		`<a href="/plugin-assets/p/a.css">g</a>` +
		`<a href="https://other.example/p">h</a>` +
		`<a href="/ai/upload/x">i</a>` +
		`<a href="/laden/birne?x=1&amp;y=2#top">j</a>`
	screen := SanitizeAdminHTML(raw)
	out := string(WithSiteBase(screen, base))

	for _, want := range []string{
		`href="https://shop.example/apfel"`,
		`href="https://shop.example/laden/birne?x=1&amp;y=2#top"`,
		`href="/admin/x"`, `href="//evil.example/"`, `href="?"`,
		`href="/media/1/a.png"`, `href="/assets/admin.css"`, `href="/plugin-assets/p/a.css"`,
		`href="https://other.example/p"`, `href="/ai/upload/x"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the result lacks %s:\n%s", want, out)
		}
	}
	if n := strings.Count(out, base); n != 2 {
		t.Errorf("%d links carry the website's address, want exactly 2:\n%s", n, out)
	}

	if got := WithSiteBase(screen, ""); got != screen {
		t.Errorf("with an empty base the screen changed:\n%s", got)
	}

	// Still balanced: parsing and writing it again changes nothing.
	if again := balance(out); again != out {
		t.Errorf("the result is not stable markup:\n%s\n%s", out, again)
	}

	// A quote in an href stays escaped and cannot open an attribute.
	quoted := string(WithSiteBase(SanitizeAdminHTML(`<a href="/x&quot; onclick=&quot;alert(1)">q</a>`), base))
	if strings.Contains(quoted, `" onclick=`) || strings.Contains(quoted, "<a href=\"https://shop.example/x\" onclick") {
		t.Errorf("a quote in the href opened an attribute: %s", quoted)
	}
}
