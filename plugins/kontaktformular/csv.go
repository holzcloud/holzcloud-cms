// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"sort"
	"strings"

	plugin "github.com/holzcloud/holzcloud-cms/sdk"
)

// asCSV turns the messages into a table to download.
//
// Why that is worth a view: an enquiry comes in and then has to be processed
// somewhere else — into an address list, into a list of sign-ups, into the
// bookkeeping. Without an export it gets typed out again, and typed out again
// it gets typed wrong.
//
// The columns are fixed: time, form, name, e-mail, subject, page, read — and
// after that one column for every field that occurred in any message. A message
// that does not have a field leaves the cell empty rather than shifting the
// columns.
// The separator is the semicolon, which is what a spreadsheet with German,
// French or Italian settings splits at, and every cell stands in quotes. No
// import in this program reads the file back; the test that reads it with
// Comma=';' is the proof that another program can.
//
// columnMessage is the column the built-in form's free text goes into.
//
// It is NOT translated, and that is the stored-value rule: it is matched
// against the operator's own field labels to see whether a column already
// exists. Translate it and the same export carries two message columns as soon
// as the admin language changes — one from this build and one from the last.
const columnMessage = "Nachricht" //nolint:german — a stored column key, not a sentence

func asCSV(liste []message) []byte {
	columns := fieldColumns(liste)

	// The header row is read by a person, so it is translated. The column
	// names further along are the operator's own field labels and are not —
	// same rule as everywhere else: a label travels, a sentence is translated.
	kopf := append([]string{
		plugin.T("Time"), plugin.T("Form"), plugin.T("Name"), plugin.T("E-mail"),
		plugin.T("Subject"), plugin.T("Page"), plugin.T("Read"),
	}, columns...)

	var buf bytes.Buffer
	// The byte-order mark, so that Excel opens the file as UTF-8. Without it a
	// Ü becomes a Ãœ, and then somebody types it out again after all. //nolint:german — names the two spellings it is about
	buf.WriteString("\ufeff")

	writeRow(&buf, entschaerfen(kopf))

	for _, n := range liste {
		read := "nein"
		if n.Read {
			read = "ja"
		}
		formular := n.FormName
		if formular == "" {
			formular = "Kontaktformular"
		}
		row := []string{n.Time, formular, n.Name, n.Email, n.Subject, n.Page, read}

		values := map[string]string{}
		for _, a := range n.Fields {
			values[a.Label] = a.Value
		}
		// The free text stands in the message column, so that the built-in form
		// and an assembled one can stand side by side in the same file.
		if n.Text != "" {
			values[columnMessage] = n.Text
		}
		for _, s := range columns {
			row = append(row, values[s])
		}

		writeRow(&buf, entschaerfen(row))
	}
	return buf.Bytes()
}

// writeRow appends one row: semicolons between the cells, every cell in quotes
// whatever it holds, an inner quote doubled. encoding/csv quotes only where its
// own separator asks for it, and a spreadsheet splitting elsewhere would then
// read an unquoted text as several cells.
func writeRow(buf *bytes.Buffer, row []string) {
	for i, cell := range row {
		if i > 0 {
			buf.WriteByte(';')
		}
		buf.WriteByte('"')
		buf.WriteString(strings.ReplaceAll(cell, `"`, `""`))
		buf.WriteByte('"')
	}
	buf.WriteByte('\n')
}

// fieldColumns are all the field labels that occur, in a stable order: first in
// the order in which they first turn up, so that a form's columns stand as they
// do on the screen.
func fieldColumns(liste []message) []string {
	gesehen := map[string]bool{}
	var out []string
	var hatText bool
	for _, n := range liste {
		for _, a := range n.Fields {
			if !gesehen[a.Label] {
				gesehen[a.Label] = true
				out = append(out, a.Label)
			}
		}
		if n.Text != "" {
			hatText = true
		}
	}
	if hatText && !gesehen[columnMessage] {
		out = append(out, columnMessage)
	}
	return out
}

// defuse turns every cell into one no spreadsheet program reads as a formula.
//
// The occasion: a cell beginning with = + - @ or a tab is evaluated as a formula
// by Excel and LibreOffice as soon as the file is opened. The content here comes
// from a visitor to the website — so somebody can write into a form field what
// then runs on the recipient's machine. A leading apostrophe takes that meaning
// away; it is the spelling both programs understand as "this is text".
//
// The quotes and the separator are writeRow's business.
//
// This rule stands twice in this directory tree. The second copy is
// internal/csv/example.go, for the CSV import's example file. This one here
// cannot be imported: it is `package main` in a wazero plugin. A change to
// either one belongs in both.
func entschaerfen(row []string) []string {
	out := make([]string, len(row))
	for i, cell := range row {
		out[i] = defuseCell(cell)
	}
	return out
}

// defuseCell puts an apostrophe before a formula wherever a spreadsheet may
// start a cell.
//
// At the very front that is = + - @, a tab or a carriage return. Further in, a
// program set to another separator than the one this file was written with
// starts a cell in the middle of a text: after a comma, a semicolon, a tab or a
// line break. There = + - @ get the apostrophe. Quotes between do not count,
// because such a program takes them off. Tab and carriage return are triggers
// at the front only, or every blank line of a message would gain an apostrophe.
func defuseCell(cell string) string {
	var b strings.Builder
	if cell != "" && (cell[0] == '\t' || cell[0] == '\r') {
		b.WriteByte('\'')
	}
	starts := true // a spreadsheet may start a cell here
	for i := 0; i < len(cell); i++ {
		switch cell[i] {
		case '=', '+', '-', '@':
			if starts {
				b.WriteByte('\'')
			}
			starts = false
		case ',', ';', '\t', '\r', '\n':
			starts = true
		case '"':
		default:
			starts = false
		}
		b.WriteByte(cell[i])
	}
	return b.String()
}

// csvFilename names the file after the day, so that two exports in the same
// folder are not the same file.
func csvFilename(liste []message) string {
	tag := "export"
	if len(liste) > 0 {
		// The key starts with the timestamp; the first ten characters are the
		// date.
		if k := newestKey(liste); len(k) >= 10 {
			tag = k[:10]
		}
	}
	return "nachrichten-" + tag + ".csv"
}

func newestKey(liste []message) string {
	keys := make([]string, 0, len(liste))
	for _, n := range liste {
		keys = append(keys, n.Key)
	}
	sort.Strings(keys)
	return keys[len(keys)-1]
}

// csvOutput is the answer the host passes on as a file.
func csvAusgabe(liste []message) (plugin.AdminOut, error) {
	body := asCSV(liste)
	return plugin.AdminOut{
		Download: &plugin.Download{
			Filename:    csvFilename(liste),
			ContentType: "text/csv",
			Body:        string(body),
		},
	}, nil
}
