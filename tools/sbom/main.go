// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

// Command sbom writes an SPDX 2.3 JSON software bill of materials for a built
// holzcloud binary.
//
// The release attaches it beside the binary as holzcloud-linux-amd64.spdx.json
// and attests it, so that whoever runs the program can see, in a format their
// own tools read, which code of others it contains and at which version.
//
// Nothing is guessed from the source tree. The module list comes from the
// binary itself: the Go linker writes the main module, every linked module and
// the toolchain version into it, and debug/buildinfo reads that back. What the
// binary embeds without the linker knowing — htmx and the fonts of the shipped
// themes — is taken from THIRD-PARTY-NOTICES.txt, the file tools/licenses
// generates and the binary carries, which is also where each package's licence
// comes from. A licence is named only when every licence text of that package
// is recognised; anything else is NOASSERTION, because a wrong identifier in an
// SBOM is worse than none.
//
// The program itself is declared with the licence of its name and mark beside
// the AGPL, because the binary embeds the mark; the text of that licence comes
// from the notices too.
//
// The output is deterministic: packages in a fixed order, no host name, no
// path, and a creation time that is the commit's, not the clock's —
// SOURCE_DATE_EPOCH if it is set, otherwise the vcs.time the binary carries.
// The same binary gives the same bytes anywhere.
//
//	go run ./tools/sbom -o holzcloud-linux-amd64.spdx.json holzcloud-linux-amd64
package main

import (
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/branding"
	"github.com/holzcloud/holzcloud-cms/internal/licenses"
)

const (
	// ownModule is this repository's module path.
	ownModule = "github.com/holzcloud/holzcloud-cms"
	// ownLicence is the licence of this program. The project states version 3
	// of the AGPL and no "or any later version", which SPDX spells -only. The
	// binary also embeds the mark and the favicon, which are under the brand
	// licence.
	ownLicence = "AGPL-3.0-only AND " + brandLicenceID
	// brandLicenceID is not on the SPDX list, so the document has to define it.
	brandLicenceID = "LicenseRef-holzcloud-Brand"
	// ownRepo is where the source lives; the document namespace is under it.
	ownRepo = "https://github.com/holzcloud/holzcloud-cms"

	noAssertion = "NOASSERTION"
)

func main() {
	out := flag.String("o", "", "write the SBOM to this file instead of standard output")
	version := flag.String("version", "", "the release version, for example v0.1.7 (default: the version the binary carries)")
	flag.Parse()
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/sbom [-o file] [-version vX.Y.Z] <binary>")
		os.Exit(2)
	}
	bin := flag.Arg(0)

	info, err := buildinfo.ReadFile(bin)
	if err != nil {
		fail(fmt.Errorf("%s: %w", bin, err))
	}
	data, err := os.ReadFile(bin)
	if err != nil {
		fail(err)
	}
	sum := sha256.Sum256(data)

	created, err := creationTime(os.Getenv("SOURCE_DATE_EPOCH"), info)
	if err != nil {
		fail(err)
	}

	doc, err := build(input{
		info:     info,
		fileName: filepath.Base(bin),
		sha256:   hex.EncodeToString(sum[:]),
		version:  *version,
		created:  created,
		notices:  licenses.Text(),
	})
	if err != nil {
		fail(err)
	}
	b, err := encode(doc)
	if err != nil {
		fail(err)
	}

	if *out == "" {
		_, err = os.Stdout.Write(b)
	} else {
		err = os.WriteFile(*out, b, 0o644)
	}
	if err != nil {
		fail(err)
	}
	if *out != "" {
		fmt.Fprintf(os.Stderr, "wrote %s (%d packages)\n", *out, len(doc.Packages))
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

// creationTime is SOURCE_DATE_EPOCH when it is set, otherwise the commit time
// the Go toolchain stamped into the binary. There is deliberately no fallback
// to the clock: a run that cannot name a reproducible time stops.
func creationTime(epoch string, info *debug.BuildInfo) (time.Time, error) {
	if epoch != "" {
		s, err := strconv.ParseInt(epoch, 10, 64)
		if err != nil {
			return time.Time{}, fmt.Errorf("SOURCE_DATE_EPOCH=%q is not a number of seconds", epoch)
		}
		return time.Unix(s, 0).UTC(), nil
	}
	if v := setting(info, "vcs.time"); v != "" {
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return time.Time{}, fmt.Errorf("vcs.time %q: %w", v, err)
		}
		return t.UTC(), nil
	}
	return time.Time{}, errors.New("the binary carries no vcs.time and SOURCE_DATE_EPOCH is not set; there is no reproducible creation time")
}

func setting(info *debug.BuildInfo, key string) string {
	for _, s := range info.Settings {
		if s.Key == key {
			return s.Value
		}
	}
	return ""
}

// The SPDX 2.3 JSON document, with only the fields this tool fills. Field order
// is the order of the output.
type document struct {
	SPDXVersion       string         `json:"spdxVersion"`
	DataLicense       string         `json:"dataLicense"`
	SPDXID            string         `json:"SPDXID"`
	Name              string         `json:"name"`
	DocumentNamespace string         `json:"documentNamespace"`
	CreationInfo      creationInfo   `json:"creationInfo"`
	Packages          []pkg          `json:"packages"`
	Relationships     []relationship `json:"relationships"`
	// SPDX 2.3 asks that every LicenseRef the document uses is defined here.
	ExtractedLicences []extractedLicence `json:"hasExtractedLicensingInfos"`
}

type extractedLicence struct {
	LicenseID     string `json:"licenseId"`
	Name          string `json:"name"`
	ExtractedText string `json:"extractedText"`
}

type creationInfo struct {
	Created  string   `json:"created"`
	Creators []string `json:"creators"`
}

type pkg struct {
	SPDXID                string        `json:"SPDXID"`
	Name                  string        `json:"name"`
	VersionInfo           string        `json:"versionInfo,omitempty"`
	PackageFileName       string        `json:"packageFileName,omitempty"`
	DownloadLocation      string        `json:"downloadLocation"`
	FilesAnalyzed         bool          `json:"filesAnalyzed"`
	Checksums             []checksum    `json:"checksums,omitempty"`
	LicenseConcluded      string        `json:"licenseConcluded"`
	LicenseDeclared       string        `json:"licenseDeclared"`
	CopyrightText         string        `json:"copyrightText"`
	Comment               string        `json:"comment,omitempty"`
	ExternalRefs          []externalRef `json:"externalRefs,omitempty"`
	PrimaryPackagePurpose string        `json:"primaryPackagePurpose,omitempty"`
}

type checksum struct {
	Algorithm     string `json:"algorithm"`
	ChecksumValue string `json:"checksumValue"`
}

type externalRef struct {
	ReferenceCategory string `json:"referenceCategory"`
	ReferenceType     string `json:"referenceType"`
	ReferenceLocator  string `json:"referenceLocator"`
}

type relationship struct {
	SPDXElementID      string `json:"spdxElementId"`
	RelationshipType   string `json:"relationshipType"`
	RelatedSPDXElement string `json:"relatedSpdxElement"`
}

// input is everything build needs, so that a test can supply it.
type input struct {
	info     *debug.BuildInfo
	fileName string
	sha256   string
	version  string
	created  time.Time
	notices  string
}

// build assembles the document: the binary, then the Go toolchain, then every
// linked module sorted by path, then htmx and the fonts in the order of the
// notices.
func build(in input) (*document, error) {
	secs := parseNotices(in.notices)
	ids := map[string]bool{}

	version := in.version
	if version == "" {
		version = in.info.Main.Version
	}
	if version == "" || version == "(devel)" {
		return nil, errors.New("the binary carries no version; pass -version")
	}

	brandName := "Name and mark of " + branding.ProductName
	brandTitle := brandName + ": " + brandLicenceID
	brand, ok := secs.byTitle[brandTitle]
	if !ok || len(brand.files) != 1 {
		return nil, fmt.Errorf("THIRD-PARTY-NOTICES.txt has no section %q with one text — run go run ./tools/licenses", brandTitle)
	}

	download := noAssertion
	if rev := setting(in.info, "vcs.revision"); rev != "" {
		download = "git+" + ownRepo + "@" + rev
	}
	main := pkg{
		SPDXID:                uniqueID(ids, "SPDXRef-Package-"+in.fileName),
		Name:                  in.fileName,
		VersionInfo:           version,
		PackageFileName:       in.fileName,
		DownloadLocation:      download,
		Checksums:             []checksum{{Algorithm: "SHA256", ChecksumValue: in.sha256}},
		LicenseConcluded:      noAssertion,
		LicenseDeclared:       ownLicence,
		CopyrightText:         noAssertion,
		ExternalRefs:          []externalRef{purlRef(golangPurl(ownModule, version))},
		PrimaryPackagePurpose: "APPLICATION",
	}
	pkgs := []pkg{main}

	goVersion := in.info.GoVersion
	stdTitle := "Go standard library and runtime: " + goVersion
	std, ok := secs.byTitle[stdTitle]
	if !ok {
		return nil, fmt.Errorf("THIRD-PARTY-NOTICES.txt has no section %q — the binary was built with another Go than the notices name", stdTitle)
	}
	pkgs = append(pkgs, pkg{
		SPDXID:                uniqueID(ids, "SPDXRef-Package-go-stdlib"),
		Name:                  "stdlib",
		VersionInfo:           goVersion,
		DownloadLocation:      noAssertion,
		LicenseConcluded:      noAssertion,
		LicenseDeclared:       declared(std),
		CopyrightText:         noAssertion,
		Comment:               "The Go standard library and runtime, linked into the binary.",
		ExternalRefs:          []externalRef{purlRef(golangPurl("stdlib", strings.TrimPrefix(goVersion, "go")))},
		PrimaryPackagePurpose: "LIBRARY",
	})

	deps := slices.Clone(in.info.Deps)
	sort.Slice(deps, func(i, j int) bool { return deps[i].Path < deps[j].Path })
	for _, d := range deps {
		title := "Module: " + d.Path + " " + d.Version
		sec, ok := secs.byTitle[title]
		if !ok {
			return nil, fmt.Errorf("%s %s is linked into the binary and missing from THIRD-PARTY-NOTICES.txt — run go run ./tools/licenses", d.Path, d.Version)
		}
		path, ver, comment := d.Path, d.Version, ""
		if d.Replace != nil {
			path, ver = d.Replace.Path, d.Replace.Version
			comment = "Replaces " + d.Path + " " + d.Version + "."
		}
		p := pkg{
			SPDXID:                uniqueID(ids, "SPDXRef-Package-go-"+path+"-"+ver),
			Name:                  path,
			VersionInfo:           ver,
			DownloadLocation:      noAssertion,
			LicenseConcluded:      noAssertion,
			LicenseDeclared:       declared(sec),
			CopyrightText:         noAssertion,
			Comment:               comment,
			PrimaryPackagePurpose: "LIBRARY",
		}
		if ver != "" {
			p.ExternalRefs = []externalRef{purlRef(golangPurl(path, ver))}
		}
		pkgs = append(pkgs, p)
	}

	for _, s := range secs.ordered {
		switch {
		case strings.HasPrefix(s.title, "htmx: "):
			ver, _, _ := strings.Cut(strings.TrimPrefix(s.title, "htmx: "), " ")
			pkgs = append(pkgs, pkg{
				SPDXID:                uniqueID(ids, "SPDXRef-Package-htmx-"+ver),
				Name:                  "htmx.org",
				VersionInfo:           ver,
				DownloadLocation:      noAssertion,
				LicenseConcluded:      noAssertion,
				LicenseDeclared:       declared(s),
				CopyrightText:         noAssertion,
				Comment:               "Served to the admin from the binary's own assets.",
				ExternalRefs:          []externalRef{purlRef("pkg:npm/htmx.org@" + purlEscape(ver))},
				PrimaryPackagePurpose: "LIBRARY",
			})
		case strings.HasPrefix(s.title, "Font licence: OFL-"):
			rest := strings.TrimPrefix(s.title, "Font licence: OFL-")
			family, themes, _ := strings.Cut(rest, " ")
			family = strings.TrimSuffix(family, ".txt")
			pkgs = append(pkgs, pkg{
				SPDXID:           uniqueID(ids, "SPDXRef-Package-font-"+family),
				Name:             family,
				DownloadLocation: noAssertion,
				LicenseConcluded: noAssertion,
				LicenseDeclared:  declared(s),
				CopyrightText:    noAssertion,
				Comment:          "Font embedded in the shipped themes " + strings.TrimSuffix(strings.TrimPrefix(themes, "(themes: "), ")") + ".",
			})
		}
	}

	rels := []relationship{{SPDXElementID: "SPDXRef-DOCUMENT", RelationshipType: "DESCRIBES", RelatedSPDXElement: main.SPDXID}}
	for _, p := range pkgs[1:] {
		rels = append(rels, relationship{SPDXElementID: main.SPDXID, RelationshipType: "CONTAINS", RelatedSPDXElement: p.SPDXID})
	}

	return &document{
		SPDXVersion:       "SPDX-2.3",
		DataLicense:       "CC0-1.0",
		SPDXID:            "SPDXRef-DOCUMENT",
		Name:              in.fileName + " " + version,
		DocumentNamespace: ownRepo + "/spdx/" + purlEscape(in.fileName) + "-" + purlEscape(version) + "-" + in.sha256,
		CreationInfo: creationInfo{
			Created:  in.created.UTC().Format("2006-01-02T15:04:05Z"),
			Creators: []string{"Tool: holzcloud-cms-tools-sbom", "Organization: holzcloud"},
		},
		Packages:      pkgs,
		Relationships: rels,
		ExtractedLicences: []extractedLicence{{
			LicenseID:     brandLicenceID,
			Name:          brandName,
			ExtractedText: brand.files[0].text,
		}},
	}, nil
}

func encode(doc *document) ([]byte, error) {
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// uniqueID turns s into an SPDX identifier (letters, digits, "." and "-") and
// makes it unique within the document.
func uniqueID(seen map[string]bool, s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 128 && (r == '.' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	id := b.String()
	for n := 2; seen[id]; n++ {
		id = b.String() + "-" + strconv.Itoa(n)
	}
	seen[id] = true
	return id
}

func purlRef(locator string) externalRef {
	return externalRef{ReferenceCategory: "PACKAGE-MANAGER", ReferenceType: "purl", ReferenceLocator: locator}
}

// golangPurl is pkg:golang/<module path>@<version>, every path segment and the
// version percent-encoded.
func golangPurl(path, version string) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = purlEscape(s)
	}
	return "pkg:golang/" + strings.Join(segs, "/") + "@" + purlEscape(version)
}

// purlEscape percent-encodes everything but the unreserved characters.
func purlEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '-' || c == '.' || c == '_' || c == '~' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// noticeFile and noticeSection are the parts of THIRD-PARTY-NOTICES.txt this
// tool reads.
type noticeFile struct {
	name string
	text string
}

type noticeSection struct {
	title string
	files []noticeFile
}

var (
	heavy = strings.Repeat("=", 80)
	light = strings.Repeat("-", 80)
)

// parsedNotices is the result of parseNotices: indexed by title and in the
// order of the file.
type parsedNotices struct {
	byTitle map[string]noticeSection
	ordered []noticeSection
}

// parseNotices splits the notices into sections and files, in the layout
// tools/licenses renders: a heavy rule, a title line, an optional
// "Replaced by:" line, then per file "File: <name>", a light rule and the text.
func parseNotices(text string) parsedNotices {
	lines := strings.SplitAfter(text, "\n")
	res := parsedNotices{byTitle: map[string]noticeSection{}}
	var cur *noticeSection
	var body *strings.Builder
	flush := func() {
		if cur == nil {
			return
		}
		if body != nil {
			cur.files[len(cur.files)-1].text = body.String()
			body = nil
		}
		res.byTitle[cur.title] = *cur
		res.ordered = append(res.ordered, *cur)
		cur = nil
	}
	next := func(i int) string {
		if i+1 < len(lines) {
			return strings.TrimSuffix(lines[i+1], "\n")
		}
		return ""
	}
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSuffix(lines[i], "\n")
		switch {
		case line == heavy && next(i) != "":
			flush()
			cur = &noticeSection{title: next(i)}
			i++
		case cur != nil && strings.HasPrefix(line, "File: ") && next(i) == light:
			if body != nil {
				cur.files[len(cur.files)-1].text = body.String()
			}
			cur.files = append(cur.files, noticeFile{name: strings.TrimPrefix(line, "File: ")})
			body = &strings.Builder{}
			i++
		case body != nil:
			body.WriteString(lines[i])
		}
	}
	flush()
	return res
}

// isLicenceText reports whether a file name marks a licence text proper, as
// tools/licenses defines it (NOTICE, PATENTS and AUTHORS are not).
func isLicenceText(name string) bool {
	up := strings.ToUpper(name)
	for _, p := range []string{"LICENSE", "LICENCE", "COPYING"} {
		if strings.HasPrefix(up, p) {
			return true
		}
	}
	return false
}

// declared is the SPDX expression for a section: the identifiers of all its
// licence texts joined with AND when every one of them is recognised, and
// NOASSERTION otherwise. In a module's section (and the Go toolchain's) the
// licence texts are the files tools/licenses counts as such; the one file of
// an htmx or a font section is its licence by definition.
func declared(s noticeSection) string {
	module := strings.HasPrefix(s.title, "Module: ") || strings.HasPrefix(s.title, "Go standard library")
	var ids []string
	for _, f := range s.files {
		if module && !isLicenceText(f.name) {
			continue
		}
		id := classify(f.text)
		if id == "" {
			return noAssertion
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return noAssertion
	}
	sort.Strings(ids)
	return strings.Join(ids, " AND ")
}

// classify names the licence of one text by phrases only that licence
// contains. It returns "" when the text is none of the few this project links,
// and also when it matches more than one: a file that gathers the licences of
// several components is the licence of none of them in particular.
func classify(text string) string {
	t := normalise(text)
	has := func(s string) bool { return strings.Contains(t, s) }
	var found []string
	if has("apache license") && has("version 2.0, january 2004") && has("terms and conditions for use, reproduction, and distribution") {
		found = append(found, "Apache-2.0")
	}
	if has("sil open font license") && has("version 1.1") {
		found = append(found, "OFL-1.1")
	}
	if has("permission is hereby granted, free of charge, to any person obtaining a copy of this software") {
		found = append(found, "MIT")
	}
	if has("permission to use, copy, modify, and/or distribute this software for any purpose with or without fee is hereby granted") {
		if has("provided that the above copyright notice and this permission notice appear in all copies") {
			found = append(found, "ISC")
		} else {
			found = append(found, "0BSD")
		}
	}
	if has("redistribution and use in source and binary forms, with or without modification, are permitted provided that the following conditions are met") {
		switch {
		case has("advertising materials"):
			return ""
		case has("to endorse or promote products derived from this software"):
			found = append(found, "BSD-3-Clause")
		default:
			found = append(found, "BSD-2-Clause")
		}
	}
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

// normalise lower-cases a text, straightens typographic quotes and collapses
// every run of white space, including line breaks, to one space.
func normalise(s string) string {
	s = strings.NewReplacer("“", `"`, "”", `"`, "‘", "'", "’", "'").Replace(strings.ToLower(s))
	return strings.Join(strings.Fields(s), " ")
}
