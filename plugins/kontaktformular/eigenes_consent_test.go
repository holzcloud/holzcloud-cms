// SPDX-FileCopyrightText: 2027 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"net/url"
	"strings"
	"testing"
)

// A submission is refused without the tick once a consent sentence is set, so
// every form that can be sent has to offer the box.
func TestAnAssembledFormAsksForConsent(t *testing.T) {
	f := formular{Key: "hoffest", Name: "Hoffest", Fields: []field{
		{Key: "name", Label: "Name", Art: ArtText, Required: true},
	}}
	const sentence = `Ja, <a href="/datenschutz">Datenschutz</a>.`

	drawn := zeichnenEigen(f, data{Consent: sentence}, url.Values{})
	for _, want := range []string{
		`<input type="checkbox" id="cf-consent-hoffest" name="einwilligung" value="1" required>`,
		`<span>` + sentence + `</span>`,
	} {
		if !strings.Contains(drawn, want) {
			t.Errorf("%q is missing:\n%s", want, drawn)
		}
	}

	refused := zeichnenEigen(f, data{
		Consent: sentence, ErrorField: fieldConsent, IsError: true, Hint: "Please agree before sending.",
	}, url.Values{})
	if !strings.Contains(refused, `required aria-invalid="true">`) {
		t.Errorf("the box is not marked as the field that is wrong:\n%s", refused)
	}
	if n := strings.Count(refused, "Please agree before sending."); n != 1 {
		t.Errorf("the refusal stands %d times in the form:\n%s", n, refused)
	}

	if without := zeichnenEigen(f, data{}, url.Values{}); strings.Contains(without, "checkbox") {
		t.Errorf("a box without a sentence:\n%s", without)
	}
}

// Continue only draws the next fields; the box Send requires must not make the
// browser hold it back.
func TestContinueDoesNotWaitForTheConsent(t *testing.T) {
	f := formular{Key: "hoffest", Fields: []field{
		{Key: "art", Label: "Art", Art: KindChoice, Choices: []string{"a", "b"}},
		{Key: "mehr", Label: "Mehr", Art: ArtText, ShowIf: "art", ShowIfValue: "a"},
	}}
	if !f.HasSteps() {
		t.Fatal("the form of this test has no second step")
	}
	drawn := zeichnenEigen(f, data{Consent: "Ja.", Path: "/hoffest"}, url.Values{})
	if !strings.Contains(drawn, `formmethod="get" formaction="/hoffest" formnovalidate>`) {
		t.Errorf("Continue is held back by the unticked box:\n%s", drawn)
	}
}
