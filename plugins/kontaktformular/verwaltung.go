// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"fmt"
	"html"
	"net/url"
	"sort"
	"strconv"
	"strings"

	plugin "github.com/holzcloud/holzcloud-cms/sdk"
)

// The screen on which forms are assembled.
//
// It has two views, and the address says which: with nothing the messages, with
// ?ansicht=formulare the list of forms, with ?ansicht=formular&kennung=… the
// editor for one. A plugin gets the query string from the host, which is what
// makes this possible at all.
//
// The field editor works like the pages' block editor: adding, moving and
// removing are submit buttons, and the screen is redrawn afterwards. Without
// JavaScript, because a plugin may bring none — and because that way it cannot
// break either.

const (
	ansichtNachrichten  = ""
	ansichtFormulare    = "formulare"
	ansichtFormular     = "formular"
	ansichtAbgewiesen   = "abgewiesen"
	ansichtEinwilligung = "einwilligung"
)

// verwaltung verteilt auf die Ansichten.
func verwaltung(in plugin.AdminIn) (plugin.AdminOut, error) {
	q, _ := url.ParseQuery(in.Query)

	if in.Method == "POST" {
		if in.ReadOnly && changesTheWebsite(in.Form) {
			return refuseReadOnly(in), nil
		}
		if out, behandelt, err := formAction(in, q); behandelt {
			return out, err
		}
		// The quarantine's two actions live here rather than in screen(),
		// because a POST carrying ?ansicht=abgewiesen never reaches screen() —
		// the switch below sends it to quarantineScreen, which would draw the
		// list again and swallow the button.
		switch {
		case len(in.Form["freigeben"]) > 0:
			return release(in.Form["freigeben"][0])
		case len(in.Form["anhang_sichern"]) > 0:
			return saveAttach(len(in.Form["anhang"]) > 0)
		case len(in.Form["einwilligung_sichern"]) > 0:
			return saveConsent(in.Form)
		case len(in.Form["verwerfen"]) > 0:
			_ = plugin.Delete(prefixQuarantine + in.Form["verwerfen"][0])
			return plugin.AdminOut{Redirect: "?ansicht=" + ansichtAbgewiesen,
				Flash: plugin.T("Discarded.")}, nil
		}
	}

	switch q.Get("ansicht") {
	case ansichtFormulare:
		return formularliste(in.ReadOnly)
	case ansichtFormular:
		return formulareditor(in, q.Get("kennung"))
	case ansichtAbgewiesen:
		return quarantineScreen()
	case ansichtEinwilligung:
		return consentScreen(in.ReadOnly)
	default:
		return screen(in)
	}
}

// --- ohne Veroeffentlichungsrecht -------------------------------------------

// publicSubmissions are the buttons whose result a visitor sees: a form is
// created, deleted or changed, the file field or the consent tick box is
// switched. Somebody without the publishing right may not press them (the
// manifest declares respects_read_only, so the host leaves this to us).
// Releasing and discarding what the spam traps caught, and everything done to
// a message, stays theirs: none of it reaches the public site.
var publicSubmissions = []string{
	"neues_formular", "loeschen_formular", "feldaktion", "sichern",
	"anhang_sichern", "einwilligung_sichern",
}

// changesTheWebsite reports whether a POST is one of publicSubmissions.
func changesTheWebsite(form map[string][]string) bool {
	for _, name := range publicSubmissions {
		if len(form[name]) > 0 {
			return true
		}
	}
	return false
}

// refuseReadOnly answers such a POST: the sentence as an error, and back to
// the view the button stood on, before anything is stored.
func refuseReadOnly(in plugin.AdminIn) plugin.AdminOut {
	back := "."
	if in.Query != "" {
		back = "?" + in.Query
	}
	return plugin.AdminOut{Redirect: back, Flash: readOnlySentence(), FlashError: true}
}

// readOnlySentence is the host's own refusal, word for word, so it is one
// catalogue key and reads the same here as on every other read-only screen.
func readOnlySentence() string {
	return plugin.T("What is changed here is online at once. Changing it is not part of your account – ask somebody who may publish.")
}

// readOnlyNotice is the sentence above a view whose controls are left out.
func readOnlyNotice() string {
	return `<p><strong>` + html.EscapeString(readOnlySentence()) + `</strong></p>`
}

// navigation is the row that switches between the views.
func navigation(aktuell string) string {
	art := func(name, label, ansicht string) string {
		class := "btn btn--sm"
		if aktuell == name {
			class += " btn--primary"
		}
		ziel := "."
		if ansicht != "" {
			ziel = "?ansicht=" + ansicht
		}
		return fmt.Sprintf(`<a class="%s" href="%s">%s</a> `, class, ziel, label)
	}
	return `<p class="table-actions">` +
		art(ansichtNachrichten, plugin.T("Messages"), "") +
		art(ansichtFormulare, plugin.T("Forms"), ansichtFormulare) +
		art(ansichtAbgewiesen, quarantineLabel(), ansichtAbgewiesen) +
		art(ansichtEinwilligung, plugin.T("Consent"), ansichtEinwilligung) +
		`</p>`
}

// --- Liste ------------------------------------------------------------------

func formularliste(readOnly bool) (plugin.AdminOut, error) {
	var b strings.Builder
	b.WriteString(navigation(ansichtFormulare))
	if readOnly {
		b.WriteString(readOnlyNotice())
	}
	fmt.Fprintf(&b, `<p>%s</p>`, plugin.T("A form of your own asks exactly what you want to know. "+
		"Put it into a page with its marker, the way you would a snippet."))

	liste := allForms()
	if len(liste) == 0 {
		fmt.Fprintf(&b, `<p class="empty">%s</p>`, plugin.T("No form of your own yet. "+
			"The built-in contact form is still available under <code>[[formular]]</code>."))
	} else {
		b.WriteString(`<table class="table"><thead><tr>` +
			fmt.Sprintf(`<th>%s</th><th>%s</th><th>%s</th><th></th>`,
				plugin.T("Form"), plugin.T("Fields"), plugin.T("Marker for the page")) +
			`</tr></thead><tbody>`)
		for _, f := range liste {
			fmt.Fprintf(&b, `<tr><td>%s</td><td>%d</td><td><code>%s</code></td><td class="table-actions">`,
				html.EscapeString(f.Name), len(f.Fields), html.EscapeString(markerFor(f.Key)))
			// Without the publishing right the editor opens to look, and
			// the link says so; there is nothing to delete.
			open := plugin.T("Edit")
			if readOnly {
				open = plugin.T("View")
			}
			fmt.Fprintf(&b, `<a class="btn btn--sm" href="?ansicht=formular&amp;kennung=%s">%s</a>`,
				html.EscapeString(f.Key), html.EscapeString(open))
			if !readOnly {
				fmt.Fprintf(&b, `<form method="POST" class="inline-form">`+
					`<input type="hidden" name="loeschen_formular" value="%s">`+
					`<button type="submit" class="btn btn--sm btn--danger">%s</button></form>`,
					html.EscapeString(f.Key), html.EscapeString(plugin.T("Delete")))
			}
			b.WriteString(`</td></tr>`)
		}
		b.WriteString(`</tbody></table>`)
	}

	if readOnly {
		return plugin.AdminOut{Title: plugin.T("Forms"), HTML: b.String()}, nil
	}
	e := html.EscapeString
	fmt.Fprintf(&b, `<form method="POST" class="stack">`+
		`<fieldset><legend>%s</legend>`+
		`<label for="neu-name">%s</label>`+
		`<input type="text" id="neu-name" name="neues_formular" required maxlength="80" `+
		`placeholder="%s">`+
		`<button type="submit" class="btn btn--primary">%s</button>`+
		`</fieldset></form>`,
		e(plugin.T("New form")), e(plugin.T("Name")),
		e(plugin.T("Signing up for the farm festival")), e(plugin.T("Create")))

	return plugin.AdminOut{Title: plugin.T("Forms"), HTML: b.String()}, nil
}

// --- Editor -----------------------------------------------------------------

func formulareditor(in plugin.AdminIn, key string) (plugin.AdminOut, error) {
	f, ok := formularLaden(key)
	if !ok {
		return plugin.AdminOut{Redirect: "?ansicht=formulare",
			Flash: plugin.T("There is no such form."), FlashError: true}, nil
	}

	e := html.EscapeString
	var b strings.Builder
	b.WriteString(navigation(ansichtFormulare))
	fmt.Fprintf(&b, `<p>%s</p>`, plugin.Tf("Place it in the page with <code>%s</code>.", e(markerFor(f.Key))))

	// Without the publishing right the form is shown as it stands: every
	// field disabled, and none of the buttons that would store it.
	readOnly := in.ReadOnly
	if readOnly {
		b.WriteString(readOnlyNotice())
		b.WriteString(`<fieldset disabled class="stack">`)
	} else {
		b.WriteString(`<form method="POST" class="stack">`)
	}
	fmt.Fprintf(&b, `<input type="hidden" name="kennung" value="%s">`, e(f.Key))

	fmt.Fprintf(&b, `<fieldset><legend>%s</legend>`, e(plugin.T("Form")))
	fmt.Fprintf(&b, `<label for="f-name">%s</label>`+
		`<input type="text" id="f-name" name="name" value="%s" maxlength="80" required>`,
		e(plugin.T("Name")), e(f.Name))
	fmt.Fprintf(&b, `<label for="f-betreff">%s</label>`+
		`<input type="text" id="f-betreff" name="betreff" value="%s" maxlength="120" `+
		`placeholder="%s">`,
		e(plugin.T("Subject of the notification")), e(f.Subject),
		e(plugin.T("Otherwise the name of the form")))
	fmt.Fprintf(&b, `<label for="f-dank">%s</label>`+
		`<input type="text" id="f-dank" name="dank" value="%s" maxlength="200" `+
		`placeholder="%s">`,
		e(plugin.T("Sentence after submitting")), e(f.Dank),
		e(plugin.T("Thank you, the message has arrived. We will be in touch.")))
	b.WriteString(`</fieldset>`)

	for i, fe := range f.Fields {
		p := "fe" + strconv.Itoa(i)
		fmt.Fprintf(&b, `<fieldset><legend>%d. %s</legend>`, i+1, e(fe.Label))
		fmt.Fprintf(&b, `<input type="hidden" name="%s.kennung" value="%s">`, p, e(fe.Key))

		fmt.Fprintf(&b, `<label for="%s-b">%s</label>`+
			`<input type="text" id="%s-b" name="%s.beschriftung" value="%s" maxlength="120" required>`,
			p, e(plugin.T("Question")), p, p, e(fe.Label))

		fmt.Fprintf(&b, `<label for="%s-a">%s</label><select id="%s-a" name="%s.art">`,
			p, e(plugin.T("Kind")), p, p)
		for _, a := range fieldKinds {
			aus := ""
			if a.Art == fe.Art {
				aus = " selected"
			}
			fmt.Fprintf(&b, `<option value="%s"%s>%s</option>`, a.Art, aus, e(plugin.T(a.Name)))
		}
		b.WriteString(`</select>`)

		fmt.Fprintf(&b, `<label for="%s-w">%s</label>`+
			`<textarea id="%s-w" name="%s.auswahl" rows="3">%s</textarea>`,
			p, e(plugin.T("Options (one per line)")), p, p, e(strings.Join(fe.Choices, "\n")))

		fmt.Fprintf(&b, `<label for="%s-h">%s</label>`+
			`<input type="text" id="%s-h" name="%s.hinweis" value="%s" maxlength="200">`,
			p, e(plugin.T("Hint under the field")), p, p, e(fe.Hint))

		an := ""
		if fe.Required {
			an = " checked"
		}
		fmt.Fprintf(&b, `<label><input type="checkbox" name="%s.pflicht" value="1"%s> `+
			`%s</label>`, p, an, e(plugin.T("Has to be filled in")))

		// The condition. Only fields that come BEFORE this one can be named:
		// a condition that looked forward would be a question whose answer
		// depends on a question that has not been asked yet.
		earlier := f.Fields[:i]
		if len(earlier) > 0 {
			fmt.Fprintf(&b, `<label for="%s-wenn">%s</label>`+
				`<select id="%s-wenn" name="%s.zeigt_wenn">`,
				p, e(plugin.T("Ask only when")), p, p)
			sel := ""
			if fe.ShowIf == "" {
				sel = " selected"
			}
			fmt.Fprintf(&b, `<option value=""%s>%s</option>`, sel, e(plugin.T("always")))
			for _, vor := range earlier {
				sel := ""
				if vor.Key == fe.ShowIf {
					sel = " selected"
				}
				fmt.Fprintf(&b, `<option value="%s"%s>%s</option>`,
					e(vor.Key), sel, e(vor.Label))
			}
			b.WriteString(`</select>`)
			fmt.Fprintf(&b, `<label for="%s-wert">%s</label>`+
				`<input type="text" id="%s-wert" name="%s.zeigt_wenn_wert" value="%s" maxlength="120">`,
				p, e(plugin.T("…is answered with")), p, p, e(fe.ShowIfValue))
			fmt.Fprintf(&b, `<p class="text-muted">%s</p>`, e(plugin.T(
				"The visitor sees a Continue button and the field appears after it. "+
					"For a tick box the value is “ja”.")))
		}

		if !readOnly {
			b.WriteString(`<p class="table-actions">`)
			actionButton(&b, "feldaktion", "hoch:"+strconv.Itoa(i), plugin.T("↑ up"), "")
			actionButton(&b, "feldaktion", "runter:"+strconv.Itoa(i), plugin.T("↓ down"), "")
			actionButton(&b, "feldaktion", "weg:"+strconv.Itoa(i), plugin.T("Remove field"), "btn--danger")
			b.WriteString(`</p>`)
		}
		b.WriteString(`</fieldset>`)
	}

	if len(f.Fields) == 0 {
		fmt.Fprintf(&b, `<p class="empty">%s</p>`, e(plugin.T("No field yet. A form with no fields is not shown.")))
	}

	if readOnly {
		b.WriteString(`</fieldset>`)
	} else {
		b.WriteString(`<p class="table-actions">`)
		actionButton(&b, "feldaktion", "neu", plugin.T("Add field"), "")
		b.WriteString(`</p>`)
		fmt.Fprintf(&b, `<p><button type="submit" name="sichern" value="1" class="btn btn--primary">`+
			`%s</button></p>`, e(plugin.T("Save form")))
		b.WriteString(`</form>`)
	}

	if _, hat := f.ersteArt(ArtEmail); !hat && len(f.Fields) > 0 {
		fmt.Fprintf(&b, `<p class="text-muted">%s</p>`, e(plugin.T("No field for an e-mail address: "+
			"an enquiry through this form then cannot be answered by mail.")))
	}

	return plugin.AdminOut{Title: plugin.Tf("Form: %s", f.Name), HTML: b.String()}, nil
}

// --- Aktionen ---------------------------------------------------------------

// formAction handles everything submitted on the two form views. The second
// return value says whether it belonged to them.
func formAction(in plugin.AdminIn, q url.Values) (plugin.AdminOut, bool, error) {
	switch {
	case len(in.Form["neues_formular"]) > 0:
		name := strings.TrimSpace(in.Form["neues_formular"][0])
		key := keyFrom(name)
		if key == "" {
			return plugin.AdminOut{Redirect: "?ansicht=formulare",
				Flash:      plugin.T("No key can be made from this name. Please use letters."),
				FlashError: true}, true, nil
		}
		if _, da := formularLaden(key); da {
			return plugin.AdminOut{Redirect: "?ansicht=formulare",
				Flash: plugin.T("A form with this key already exists."), FlashError: true}, true, nil
		}
		f := formular{Key: key, Name: name}
		if err := save(f.clean()); err != nil {
			return plugin.AdminOut{}, true, err
		}
		return plugin.AdminOut{Redirect: "?ansicht=formular&kennung=" + key,
			Flash: plugin.T("Created. Now set the fields.")}, true, nil

	case len(in.Form["loeschen_formular"]) > 0:
		key := in.Form["loeschen_formular"][0]
		if reKey.MatchString(key) {
			_ = plugin.Delete(praefixFormular + key)
		}
		// The messages that have already come in stay: they are the reason the
		// form existed, and disappearing with it would be the opposite of what
		// somebody expects when tidying up.
		return plugin.AdminOut{Redirect: "?ansicht=formulare",
			Flash: plugin.T("Form deleted. The messages that came in stay.")}, true, nil

	case len(in.Form["feldaktion"]) > 0, len(in.Form["sichern"]) > 0:
		return storeForm(in, q)
	}
	return plugin.AdminOut{}, false, nil
}

// storeForm reads the editor, applies an action and stores.
//
// An action stores too: the editor is a form, and a button submits everything
// anyway. Storing nothing would mean that adding a field discards everything
// already typed beside it.
func storeForm(in plugin.AdminIn, q url.Values) (plugin.AdminOut, bool, error) {
	key := firstValue(in.Form, "kennung")
	f, ok := formularLaden(key)
	if !ok {
		return plugin.AdminOut{Redirect: "?ansicht=formulare",
			Flash: plugin.T("There is no such form."), FlashError: true}, true, nil
	}

	f.Name = firstValue(in.Form, "name")
	f.Subject = firstValue(in.Form, "betreff")
	f.Dank = firstValue(in.Form, "dank")
	f.Fields = fieldsFromForm(in.Form)

	if aktion := firstValue(in.Form, "feldaktion"); aktion != "" {
		f.Fields = fieldAction(f.Fields, aktion)
	}

	f = f.clean()
	if err := save(f); err != nil {
		return plugin.AdminOut{}, true, err
	}
	out := plugin.AdminOut{Redirect: "?ansicht=formular&kennung=" + f.Key}
	if firstValue(in.Form, "sichern") != "" {
		out.Flash = plugin.T("Form saved.")
	}
	return out, true, nil
}

// fieldsFromForm reads the field list. As in the block editor the names carry a
// number, and the numbers are handed out afresh on reading — so a removed field
// leaves no gap.
func fieldsFromForm(form map[string][]string) []field {
	slots := map[int]*field{}
	for key, values := range form {
		if !strings.HasPrefix(key, "fe") || len(values) == 0 {
			continue
		}
		rest := key[2:]
		punkt := strings.IndexByte(rest, '.')
		if punkt <= 0 {
			continue
		}
		n, err := strconv.Atoi(rest[:punkt])
		if err != nil || n < 0 {
			continue
		}
		fe, da := slots[n]
		if !da {
			fe = &field{}
			slots[n] = fe
		}
		switch rest[punkt+1:] {
		case "kennung":
			fe.Key = values[0]
		case "beschriftung":
			fe.Label = values[0]
		case "art":
			fe.Art = values[0]
		case "hinweis":
			fe.Hint = values[0]
		case "pflicht":
			fe.Required = values[0] != ""
		case "auswahl":
			fe.Choices = rows(values[0])
		case "zeigt_wenn":
			fe.ShowIf = values[0]
		case "zeigt_wenn_wert":
			fe.ShowIfValue = values[0]
		}
	}

	nummern := make([]int, 0, len(slots))
	for n := range slots {
		nummern = append(nummern, n)
	}
	sort.Ints(nummern)

	out := make([]field, 0, len(nummern))
	for _, n := range nummern {
		out = append(out, *slots[n])
	}
	return out
}

// fieldAction moves, removes or adds a field.
func fieldAction(fields []field, aktion string) []field {
	name, arg, _ := strings.Cut(aktion, ":")
	if name == "neu" {
		if len(fields) >= maxFields {
			return fields
		}
		return append(fields, field{Label: plugin.T("New question"), Art: ArtText})
	}
	n, err := strconv.Atoi(arg)
	if err != nil || n < 0 || n >= len(fields) {
		return fields
	}
	switch name {
	case "weg":
		return append(fields[:n:n], fields[n+1:]...)
	case "hoch":
		if n > 0 {
			fields[n-1], fields[n] = fields[n], fields[n-1]
		}
	case "runter":
		if n < len(fields)-1 {
			fields[n], fields[n+1] = fields[n+1], fields[n]
		}
	}
	return fields
}

func rows(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var out []string
	for _, z := range strings.Split(s, "\n") {
		if z = strings.TrimSpace(z); z != "" {
			out = append(out, z)
		}
	}
	return out
}

func firstValue(form map[string][]string, name string) string {
	if v := form[name]; len(v) > 0 {
		return strings.TrimSpace(v[0])
	}
	return ""
}

// --- die Quarantaene --------------------------------------------------------

// quarantineLabel carries the count, so a false positive is visible from the
// other two screens. An operator who never opens this screen is exactly the one
// whose visitor is being turned away, and a tab with no number on it is a tab
// nobody clicks.
func quarantineLabel() string {
	alle, err := plugin.List(prefixQuarantine, 200)
	if err != nil || len(alle) == 0 {
		return plugin.T("Turned away")
	}
	return plugin.Tf("Turned away (%d)", len(alle))
}

func quarantineScreen() (plugin.AdminOut, error) {
	alle, err := plugin.List(prefixQuarantine, 200)
	if err != nil {
		return plugin.AdminOut{}, err
	}
	liste := lesen(alle)
	sort.Slice(liste, func(i, j int) bool { return liste[i].Key > liste[j].Key })

	e := html.EscapeString
	var b strings.Builder
	b.WriteString(navigation(ansichtAbgewiesen))
	fmt.Fprintf(&b, `<p class="text-muted">%s</p>`, e(plugin.T(
		"Submissions the spam traps turned away. They are answered exactly like a "+
			"success, because a robot that learns it was refused learns how to get past "+
			"the filter — which means a person refused wrongly never finds out, and "+
			"neither would you. Almost everything here is a robot. What is not belongs "+
			"in the messages.")))

	if len(liste) == 0 {
		fmt.Fprintf(&b, `<p class="empty">%s</p>`,
			e(plugin.T("Nothing has been turned away.")))
		return plugin.AdminOut{Title: plugin.T("Turned away"), HTML: b.String()}, nil
	}

	fmt.Fprintf(&b, `<p class="text-muted">%s</p>`,
		e(plugin.Tf("The newest %d are kept; older ones fall away.", maxQuarantine)))

	for _, n := range liste {
		fmt.Fprintf(&b, `<article class="card">`)
		why := quarantineReasons[n.RefusedFor]
		if why == "" {
			why = n.RefusedFor
		}
		fmt.Fprintf(&b, `<p class="text-muted"><strong>%s</strong> · %s</p>`,
			e(plugin.T(why)), e(shortDate(n.Time)))
		fmt.Fprintf(&b, `<p class="text-muted">%s &lt;%s&gt;</p>`, e(n.Name), e(n.Email))
		if n.Subject != "" {
			fmt.Fprintf(&b, `<p><strong>%s</strong></p>`, e(n.Subject))
		}
		fmt.Fprintf(&b, `<pre class="message-body">%s</pre>`, e(n.Text))
		b.WriteString(`<p class="table-actions">`)
		button(&b, "freigeben", n.Key, plugin.T("This was real — into the messages"), "")
		button(&b, "verwerfen", n.Key, plugin.T("Discard"), "btn--danger")
		b.WriteString(`</p></article>`)
	}
	return plugin.AdminOut{Title: plugin.T("Turned away"), HTML: b.String()}, nil
}

// --- die Einwilligung -------------------------------------------------------

func consentScreen(readOnly bool) (plugin.AdminOut, error) {
	e := html.EscapeString
	var b strings.Builder
	b.WriteString(navigation(ansichtEinwilligung))
	// The tick box and the file field are part of every public form, so
	// without the publishing right both are shown and neither can be saved.
	if readOnly {
		b.WriteString(readOnlyNotice())
	}
	// formOpen and saveButton are the two places the read-only view differs: a
	// disabled fieldset instead of a form, and no button.
	formOpen := `<form method="POST" class="stack">`
	formClose := `</form>`
	if readOnly {
		formOpen = `<fieldset disabled class="stack">`
		formClose = `</fieldset>`
	}
	saveButton := func(name string) string {
		if readOnly {
			return ""
		}
		return `<p><button type="submit" name="` + name + `" value="1" class="btn btn--primary">` +
			e(plugin.T("Save")) + `</button></p>`
	}

	fmt.Fprintf(&b, `<p>%s</p>`, plugin.T(
		"A tick box above the send button, with your own sentence beside it. Leave the "+
			"field empty and the form has no tick box — which is how it was before this "+
			"existed, and stays for every form that does not need one."))
	fmt.Fprintf(&b, `<p class="text-muted">%s</p>`, e(plugin.T(
		"What the person ticked is stored word for word with their message, together "+
			"with the moment. That is the point of writing it here rather than on a page "+
			"somewhere: if you reword it next year, you can still say what each person "+
			"actually agreed to.")))

	// One box per language the website publishes in. A website with one
	// language sees exactly the one box it saw before.
	//
	// The first language's box is the one that also answers for a language left
	// empty, so it is not optional and the others are.
	sprachen := siteLocales()
	if len(sprachen) == 0 {
		sprachen = []plugin.Locale{{}}
	}
	current := consentTextExact("")
	if current == "" {
		current = consentTextExact(sprachen[0].Tag)
	}

	b.WriteString(formOpen)
	for i, l := range sprachen {
		wort := l.Name
		if wort == "" {
			wort = l.Tag
		}
		name := "einwilligungstext"
		wert := current
		beschriftung := plugin.T("The sentence beside the tick box")
		if wort != "" {
			beschriftung = plugin.Tf("The sentence in %s", wort)
		}
		if i > 0 {
			name = "einwilligungstext:" + l.Tag
			wert = consentTextExact(l.Tag)
		}
		id := "ew" + strconv.Itoa(i)
		fmt.Fprintf(&b, `<label for="%s">%s</label>`+
			`<textarea id="%s" name="%s" rows="3" maxlength="%d" placeholder="%s">%s</textarea>`,
			e(id), e(beschriftung), e(id), e(name), maxConsent,
			e(plugin.T("I agree that my details will be stored in order to answer my enquiry.")),
			e(wert))
		if i > 0 && strings.TrimSpace(wert) == "" && strings.TrimSpace(current) != "" {
			// Said once per language that has none, because the fallback is
			// silent otherwise: a visitor reading this page in that language
			// is asked to agree to a sentence in another.
			fmt.Fprintf(&b, `<p class="text-muted">%s</p>`, e(plugin.Tf(
				"Empty: a visitor reading the page in %s is shown the first sentence, "+
					"in a language they may not read.", wort)))
		}
	}
	fmt.Fprintf(&b, `<p class="text-muted">%s %s</p>%s%s`,
		plugin.T("A link may stand inside it, written as HTML: "+
			`&lt;a href="/datenschutz"&gt;Privacy&lt;/a&gt;. `+
			"Whoever has to follow a link to find out what they are agreeing to has not "+
			"agreed to it, so the sentence itself has to say it."),
		e(plugin.T("Links, bold, italic and line breaks are kept; any other HTML is removed.")),
		saveButton("einwilligung_sichern"), formClose)

	// The boxes above show what was typed; this shows what visitors get.
	if shown := consentSentence(current); shown != "" {
		fmt.Fprintf(&b, `<div class="card"><p class="text-muted">%s</p><p>%s</p></div>`,
			e(plugin.T("This is how it stands beside the box:")), shown)
	}

	// The attachment field lives on this screen and not on one of its own,
	// because it is the same kind of decision: both let a stranger put
	// something on the operator's server, and both are off until asked for.
	an := ""
	if attachWanted() {
		an = " checked"
	}
	fmt.Fprintf(&b, `%s<fieldset><legend>%s</legend>`+
		`<label><input type="checkbox" name="anhang" value="1"%s> %s</label>`+
		`<p class="text-muted">%s</p>`+
		`%s</fieldset>%s`,
		formOpen, e(plugin.T("Attachment")), an,
		e(plugin.T("Let people attach files")),
		e(plugin.Tf("At most %d files per message, and only the kinds the media library already takes — "+
			"checked by their content and not by what the browser claims. They land in this "+
			"website's media, where you can see and delete them. Off to begin with: switching it "+
			"on means strangers may put files on this server.", maxAttachments)),
		saveButton("anhang_sichern"), formClose)

	return plugin.AdminOut{Title: plugin.T("Consent"), HTML: b.String()}, nil
}

// saveConsent writes the sentences, or removes the tick box when the first one
// is emptied.
//
// The first language's box is the whole switch: emptying it takes the tick box
// off every form in every language, because a form that still asked in one
// language after the operator cleared the sentence would be asking for consent
// to words they have withdrawn. The other languages are cleared with it.
func saveConsent(form map[string][]string) (plugin.AdminOut, error) {
	text := clip(firstValue(form, "einwilligungstext"), maxConsent)
	sprachen := siteLocales()

	if text == "" {
		for _, l := range sprachen {
			if err := plugin.Delete(consentKey(l.Tag)); err != nil {
				return plugin.AdminOut{}, err
			}
		}
		if err := plugin.Delete(keyConsent); err != nil {
			return plugin.AdminOut{}, err
		}
		return plugin.AdminOut{Redirect: "?ansicht=" + ansichtEinwilligung,
			Flash: plugin.T("The tick box is switched off.")}, nil
	}
	if err := plugin.Set(keyConsent, text); err != nil {
		return plugin.AdminOut{}, err
	}
	// Every other language the website publishes in. A box left empty deletes
	// that language's sentence rather than keeping an old one the operator can
	// no longer see.
	for i, l := range sprachen {
		if i == 0 || l.Tag == "" {
			continue
		}
		eigen := clip(firstValue(form, "einwilligungstext:"+l.Tag), maxConsent)
		if eigen == "" {
			if err := plugin.Delete(consentKey(l.Tag)); err != nil {
				return plugin.AdminOut{}, err
			}
			continue
		}
		if err := plugin.Set(consentKey(l.Tag), eigen); err != nil {
			return plugin.AdminOut{}, err
		}
	}
	return plugin.AdminOut{Redirect: "?ansicht=" + ansichtEinwilligung,
		Flash: plugin.T("Saved.")}, nil
}

// saveAttach switches the file field on or off.
func saveAttach(on bool) (plugin.AdminOut, error) {
	if !on {
		if err := plugin.Delete(keyAttach); err != nil {
			return plugin.AdminOut{}, err
		}
		return plugin.AdminOut{Redirect: "?ansicht=" + ansichtEinwilligung,
			Flash: plugin.T("The attachment field is switched off.")}, nil
	}
	if err := plugin.Set(keyAttach, "1"); err != nil {
		return plugin.AdminOut{}, err
	}
	return plugin.AdminOut{Redirect: "?ansicht=" + ansichtEinwilligung,
		Flash: plugin.T("The attachment field is switched on.")}, nil
}
