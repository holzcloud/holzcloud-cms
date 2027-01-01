// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"
)

// The record of a consent is the sentence as the visitor read it, not the HTML
// it was shown with.
func TestTheConsentRecordHoldsNoEntities(t *testing.T) {
	const sentence = `Ja zu AGB & Datenschutz, Alter > 16`
	rec := privacyRecord("m1", message{Consent: consentSentence(sentence), ConsentTime: "2027-01-01T10:00:00Z"})

	for _, f := range rec.Fields {
		if f.Name == "consent" {
			if !strings.Contains(f.Value, sentence) {
				t.Errorf("consent = %q, want the sentence %q in it", f.Value, sentence)
			}
			return
		}
	}
	t.Fatal("no consent in the record")
}
