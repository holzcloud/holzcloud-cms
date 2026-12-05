// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"encoding/json"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/branding"
	"github.com/holzcloud/holzcloud-cms/internal/licenses"
)

const (
	mitText = `Copyright (c) 2020 Somebody

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND.
`
	bsd3Text = `Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:
   * Neither the name of Somebody nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.
`
	bsd2Text = `Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:
1. Redistributions of source code must retain the above copyright notice.
2. Redistributions in binary form must reproduce the above copyright notice.
`
	apacheText = `
                                 Apache License
                           Version 2.0, January 2004

   TERMS AND CONDITIONS FOR USE, REPRODUCTION, AND DISTRIBUTION
`
	zeroBSDText = `Permission to use, copy, modify, and/or distribute this software for
any purpose with or without fee is hereby granted.

THE SOFTWARE IS PROVIDED “AS IS” AND THE AUTHOR DISCLAIMS ALL WARRANTIES.
`
	iscText = `Permission to use, copy, modify, and/or distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.
`
)

const brandText = "holzcloud Brand Licence\nCopyright (C) somebody\n"

// SPDX 2.3 asks that every LicenseRef used in a document is defined in it.
func TestTheBrandLicenceIsDeclaredAndDefined(t *testing.T) {
	var doc struct {
		Packages []struct {
			LicenseDeclared string `json:"licenseDeclared"`
		} `json:"packages"`
		Infos []struct {
			LicenseID     string `json:"licenseId"`
			Name          string `json:"name"`
			ExtractedText string `json:"extractedText"`
		} `json:"hasExtractedLicensingInfos"`
	}
	if err := json.Unmarshal(render(t, fixture()), &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc.Packages[0].LicenseDeclared; got != "AGPL-3.0-only AND LicenseRef-holzcloud-Brand" {
		t.Errorf("the program is declared as %q", got)
	}
	if len(doc.Infos) != 1 || doc.Infos[0].LicenseID != "LicenseRef-holzcloud-Brand" || doc.Infos[0].Name == "" ||
		strings.TrimSpace(doc.Infos[0].ExtractedText) != strings.TrimSpace(brandText) {
		t.Errorf("hasExtractedLicensingInfos = %+v", doc.Infos)
	}

	in := fixture()
	in.notices = notices(noticeSection{title: "Go standard library and runtime: go1.26.11", files: []noticeFile{{"LICENSE", bsd3Text}}})
	in.info.Deps = nil
	if _, err := build(in); err == nil {
		t.Error("notices without the brand licence were accepted")
	}
}

func TestClassifyNamesOnlyWhatItRecognisesUniquely(t *testing.T) {
	cases := map[string]string{
		"mit":             mitText,
		"bsd3":            bsd3Text,
		"bsd2":            bsd2Text,
		"apache":          apacheText,
		"0bsd":            zeroBSDText,
		"isc":             iscText,
		"ofl":             "This Font Software is licensed under the SIL Open Font License, Version 1.1.",
		"bsd4":            bsd3Text + "\n3. All advertising materials mentioning features or use of this software\n",
		"two in one file": mitText + "\n" + bsd3Text,
		"unknown":         "The authors disclaim copyright to this source code.",
	}
	want := map[string]string{
		"mit": "MIT", "bsd3": "BSD-3-Clause", "bsd2": "BSD-2-Clause", "apache": "Apache-2.0",
		"0bsd": "0BSD", "isc": "ISC", "ofl": "OFL-1.1",
		"bsd4": "", "two in one file": "", "unknown": "",
	}
	for name, text := range cases {
		if got := classify(text); got != want[name] {
			t.Errorf("%s: got %q, want %q", name, got, want[name])
		}
	}
}

// notices renders sections the way tools/licenses lays them out.
func notices(secs ...noticeSection) string {
	var b strings.Builder
	b.WriteString("Third-party notices\n===================\n\nPreamble.\n\n")
	for _, s := range secs {
		b.WriteString(heavy + "\n" + s.title + "\n")
		for _, f := range s.files {
			b.WriteString("File: " + f.name + "\n" + light + "\n" + f.text + "\n")
		}
	}
	return b.String()
}

func fixture() input {
	return input{
		info: &debug.BuildInfo{
			GoVersion: "go1.26.11",
			Main:      debug.Module{Path: ownModule, Version: "v0.1.7"},
			Deps: []*debug.Module{
				{Path: "example.org/zeta", Version: "v2.0.0+incompatible"},
				{Path: "example.org/alpha", Version: "v1.0.0", Replace: &debug.Module{Path: "example.org/fork", Version: "v1.0.1"}},
				{Path: "example.org/multi", Version: "v0.3.0"},
			},
			Settings: []debug.BuildSetting{
				{Key: "vcs.revision", Value: "0123456789abcdef0123456789abcdef01234567"},
				{Key: "vcs.time", Value: "2026-12-01T10:00:00Z"},
			},
		},
		fileName: "holzcloud-linux-amd64",
		sha256:   strings.Repeat("ab", 32),
		created:  time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC),
		notices: notices(
			noticeSection{title: "Name and mark of " + branding.ProductName + ": LicenseRef-holzcloud-Brand", files: []noticeFile{{"LicenseRef-holzcloud-Brand.txt", brandText}}},
			noticeSection{title: "Go standard library and runtime: go1.26.11", files: []noticeFile{{"LICENSE", bsd3Text}, {"PATENTS", "Additional IP Rights Grant"}}},
			noticeSection{title: "Module: example.org/alpha v1.0.0", files: []noticeFile{{"LICENSE", mitText}}},
			noticeSection{title: "Module: example.org/multi v0.3.0", files: []noticeFile{{"AUTHORS", "Somebody"}, {"LICENSE", bsd3Text}, {"LICENSE-3RD-PARTY.md", mitText + bsd2Text}}},
			noticeSection{title: "Module: example.org/zeta v2.0.0+incompatible", files: []noticeFile{{"LICENSE.txt", apacheText}, {"NOTICE", "Copyright Zeta"}}},
			noticeSection{title: "htmx: 2.0.11 (cmd/holzcloud/assets/htmx.min.js)", files: []noticeFile{{"htmx.LICENSE", zeroBSDText}}},
			noticeSection{title: "Font licence: OFL-Manrope.txt (themes: holzcloud, rudel)", files: []noticeFile{{"OFL-Manrope.txt", "SIL OPEN FONT LICENSE Version 1.1"}}},
		),
	}
}

func render(t *testing.T, in input) []byte {
	t.Helper()
	doc, err := build(in)
	if err != nil {
		t.Fatal(err)
	}
	b, err := encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestTheDocumentIsCompleteAndRepeatable(t *testing.T) {
	a, b := render(t, fixture()), render(t, fixture())
	if !bytes.Equal(a, b) {
		t.Fatal("the same input gave different bytes")
	}

	var doc document
	if err := json.Unmarshal(a, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SPDXVersion != "SPDX-2.3" || doc.DataLicense != "CC0-1.0" || doc.SPDXID != "SPDXRef-DOCUMENT" {
		t.Fatalf("header: %+v", doc)
	}
	if doc.CreationInfo.Created != "2026-12-01T10:00:00Z" {
		t.Fatalf("created = %q", doc.CreationInfo.Created)
	}
	if !strings.HasSuffix(doc.DocumentNamespace, "/holzcloud-linux-amd64-v0.1.7-"+strings.Repeat("ab", 32)) {
		t.Fatalf("namespace = %q", doc.DocumentNamespace)
	}

	type row struct{ name, version, licence, purl string }
	var got []row
	for _, p := range doc.Packages {
		r := row{p.Name, p.VersionInfo, p.LicenseDeclared, ""}
		if len(p.ExternalRefs) == 1 {
			r.purl = p.ExternalRefs[0].ReferenceLocator
		}
		got = append(got, r)
	}
	want := []row{
		{"holzcloud-linux-amd64", "v0.1.7", "AGPL-3.0-only AND LicenseRef-holzcloud-Brand", "pkg:golang/github.com/holzcloud/holzcloud-cms@v0.1.7"},
		{"stdlib", "go1.26.11", "BSD-3-Clause", "pkg:golang/stdlib@1.26.11"},
		// Sorted by the path the binary was built against; a replaced module
		// is listed under its replacement.
		{"example.org/fork", "v1.0.1", "MIT", "pkg:golang/example.org/fork@v1.0.1"},
		// A licence file gathering several licences makes the whole NOASSERTION.
		{"example.org/multi", "v0.3.0", "NOASSERTION", "pkg:golang/example.org/multi@v0.3.0"},
		{"example.org/zeta", "v2.0.0+incompatible", "Apache-2.0", "pkg:golang/example.org/zeta@v2.0.0%2Bincompatible"},
		{"htmx.org", "2.0.11", "0BSD", "pkg:npm/htmx.org@2.0.11"},
		{"Manrope", "", "OFL-1.1", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d packages %v\nwant %d %v", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("package %d: got %+v\nwant %+v", i, got[i], want[i])
		}
	}

	main := doc.Packages[0]
	if len(main.Checksums) != 1 || main.Checksums[0].Algorithm != "SHA256" || main.Checksums[0].ChecksumValue != strings.Repeat("ab", 32) {
		t.Errorf("the binary's checksum is not recorded: %+v", main.Checksums)
	}
	if main.DownloadLocation != "git+https://github.com/holzcloud/holzcloud-cms@0123456789abcdef0123456789abcdef01234567" {
		t.Errorf("downloadLocation = %q", main.DownloadLocation)
	}

	// The document describes the binary, and the binary contains every other
	// package, each exactly once.
	if len(doc.Relationships) != len(doc.Packages) {
		t.Fatalf("%d relationships for %d packages", len(doc.Relationships), len(doc.Packages))
	}
	if r := doc.Relationships[0]; r.SPDXElementID != "SPDXRef-DOCUMENT" || r.RelationshipType != "DESCRIBES" || r.RelatedSPDXElement != main.SPDXID {
		t.Errorf("first relationship: %+v", r)
	}
	ids := map[string]bool{}
	for _, p := range doc.Packages {
		if ids[p.SPDXID] {
			t.Errorf("duplicate SPDXID %s", p.SPDXID)
		}
		ids[p.SPDXID] = true
		if strings.Trim(p.SPDXID, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789.-") != "" {
			t.Errorf("SPDXID %q has characters SPDX does not allow", p.SPDXID)
		}
	}
	for _, r := range doc.Relationships[1:] {
		if r.SPDXElementID != main.SPDXID || r.RelationshipType != "CONTAINS" || !ids[r.RelatedSPDXElement] {
			t.Errorf("relationship %+v", r)
		}
	}
}

func TestAModuleMissingFromTheNoticesStopsTheRun(t *testing.T) {
	in := fixture()
	in.info.Deps = append(in.info.Deps, &debug.Module{Path: "example.org/stranger", Version: "v1.0.0"})
	_, err := build(in)
	if err == nil || !strings.Contains(err.Error(), "example.org/stranger v1.0.0") {
		t.Fatalf("a module with no notices section was accepted or not named: %v", err)
	}
}

func TestAnotherGoThanTheNoticesNameStopsTheRun(t *testing.T) {
	in := fixture()
	in.info.GoVersion = "go1.99.0"
	if _, err := build(in); err == nil {
		t.Fatal("a binary built with a Go the notices do not name was accepted")
	}
}

func TestTheVersionFlagWinsOverTheBinarysOwn(t *testing.T) {
	in := fixture()
	in.info.Main.Version = "(devel)"
	if _, err := build(in); err == nil {
		t.Fatal("a binary with no version and no -version was accepted")
	}
	in.version = "v0.1.8"
	doc, err := build(in)
	if err != nil {
		t.Fatal(err)
	}
	if doc.Packages[0].VersionInfo != "v0.1.8" {
		t.Fatalf("version = %q", doc.Packages[0].VersionInfo)
	}
}

func TestTheCreationTimeIsNeverTheClock(t *testing.T) {
	info := fixture().info
	got, err := creationTime("1700000000", info)
	if err != nil || !got.Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("SOURCE_DATE_EPOCH: %v %v", got, err)
	}
	got, err = creationTime("", info)
	if err != nil || !got.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("vcs.time: %v %v", got, err)
	}
	if _, err := creationTime("", &debug.BuildInfo{}); err == nil {
		t.Fatal("no time source, and still a time")
	}
	if _, err := creationTime("yesterday", info); err == nil {
		t.Fatal("a malformed SOURCE_DATE_EPOCH was accepted")
	}
}

// The real notices: every module section and the toolchain must parse into
// at least one licence text, and the ones whose licence is a single known
// text must be recognised. A change in the layout tools/licenses writes shows
// up here rather than as a release SBOM full of NOASSERTION.
func TestTheShippedNoticesAreReadable(t *testing.T) {
	secs := parseNotices(licenses.Text())
	var modules, named int
	for _, s := range secs.ordered {
		if len(s.files) == 0 {
			t.Errorf("section %q has no files", s.title)
		}
		for _, f := range s.files {
			if strings.TrimSpace(f.text) == "" {
				t.Errorf("%s: %s is empty", s.title, f.name)
			}
		}
		switch {
		case strings.HasPrefix(s.title, "Go standard library and runtime: "):
			if got := declared(s); got != "BSD-3-Clause" {
				t.Errorf("the Go toolchain is %q", got)
			}
		case strings.HasPrefix(s.title, "htmx: "):
			if got := declared(s); got != "0BSD" {
				t.Errorf("htmx is %q", got)
			}
		case strings.HasPrefix(s.title, "Font licence: "):
			if got := declared(s); got != "OFL-1.1" {
				t.Errorf("%s is %q", s.title, got)
			}
		case strings.HasPrefix(s.title, "Module: "):
			modules++
			if declared(s) != noAssertion {
				named++
			}
		}
	}
	if modules < 20 {
		t.Fatalf("only %d module sections parsed", modules)
	}
	// Three modules ship more than one licence text (modernc.org/libc,
	// memory and sqlite); every other one carries one recognisable licence.
	if modules-named > 3 {
		t.Errorf("%d of %d modules have no recognised licence", modules-named, modules)
	}
}
