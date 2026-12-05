// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

// Command licenses writes the third-party licence texts the binary carries
// into internal/licenses/THIRD-PARTY-NOTICES.txt.
//
// holzcloud-CMS is AGPL-3.0, and what it redistributes is a binary that links
// a few dozen modules of other people's Go code and the Go runtime itself,
// serves htmx, and ships fonts in three themes. The MIT and BSD-3-Clause
// licences ask for their notice and text to travel with a binary, Apache-2.0
// (wazero) asks for its licence and the content of its NOTICE file, and the SIL
// Open Font License asks for its text beside every copy of the fonts. None of
// that was shipped. This program gathers all of it into one file the program
// embeds, so `holzcloud licenses` prints it, the admin About page links it and
// every release attaches it.
//
// Nothing is retyped here. Every file is copied byte for byte from where the
// licence's author put it: the module root of each dependency, the Go
// toolchain's GOROOT, the htmx tarball's LICENSE kept beside htmx.min.js, the
// OFL texts kept beside the fonts.
//
// One text in the file is the program's own: the licence of its name and mark
// (LICENSES/LicenseRef-holzcloud-Brand.txt). The binary embeds the mark and
// that licence is not the AGPL, so it travels the same way as the others. What this tool adds is order and a heading.
// The output has no date, no host name and no path of the machine it ran on, so
// the same inputs give the same bytes anywhere, which is what makes -check
// meaningful.
//
// The module set is the union of what ./cmd/holzcloud and its tests link on
// linux/amd64 (the release), linux/arm64 (the deploy container on an arm64
// host) and darwin/arm64 and darwin/amd64 (where `go test` runs on a developer
// machine and sees two more modules). A module with no licence file at its
// root stops the run: it has to be verified at its source before it is linked.
//
// Every go command this tool starts runs with the toolchain go.mod names, not
// the one on the machine, so the Go licence text and the Go version in the
// heading are the same on a contributor's Mac and on the runner.
//
//	go run ./tools/licenses          write the file
//	go run ./tools/licenses -check   say whether the file on disk is current
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/branding"
)

const (
	// outFile is the generated file, relative to the repository root.
	outFile = "internal/licenses/THIRD-PARTY-NOTICES.txt"
	// themeRoot is where the shipped themes live.
	themeRoot = "cmd/holzcloud/templates/public"
	// htmxJS and htmxLicence are the vendored script and the text beside it.
	htmxJS      = "cmd/holzcloud/assets/htmx.min.js"
	htmxLicence = "cmd/holzcloud/assets/htmx.LICENSE"
	// brandLicence is the licence of the program's name and mark.
	brandLicence = "LICENSES/LicenseRef-holzcloud-Brand.txt"
	// ownModule is this repository's module path; it is not a third party.
	ownModule = "github.com/holzcloud/holzcloud-cms"
)

// targets are the platforms whose linked modules go into the file.
var targets = []struct{ goos, goarch string }{
	{"linux", "amd64"},
	{"linux", "arm64"},
	{"darwin", "arm64"},
	{"darwin", "amd64"},
}

// scrubbed are the variables a child go process must not inherit: each one
// changes which packages are listed or which toolchain answers.
var scrubbed = []string{"GOOS", "GOARCH", "CGO_ENABLED", "GOTOOLCHAIN", "GOFLAGS", "GOEXPERIMENT"}

// file is one licence file, held exactly as it lies on disk.
type file struct {
	name string
	data []byte
}

// section is one titled block of the output.
type section struct {
	title    string
	replaced string // "<path> <version>" of a replace directive, or empty
	files    []file
}

func main() {
	check := flag.Bool("check", false, "report whether the file on disk is current")
	root := flag.String("root", ".", "repository root")
	flag.Parse()

	secs, err := gather(*root)
	if err != nil {
		fail(err)
	}
	want := render(secs)
	path := filepath.Join(*root, outFile)

	have, _ := os.ReadFile(path)
	if *check {
		if !bytes.Equal(have, want) {
			fmt.Fprintf(os.Stderr, "%s is not current. Regenerate it with: go run ./tools/licenses\n", outFile)
			os.Exit(1)
		}
		fmt.Printf("%s is current (%d sections, %d bytes)\n", outFile, len(secs), len(want))
		return
	}
	if bytes.Equal(have, want) {
		fmt.Printf("nothing to do; %s is current (%d sections, %d bytes)\n", outFile, len(secs), len(want))
		return
	}
	if err := writeAtomically(path, want); err != nil {
		fail(err)
	}
	fmt.Printf("wrote %s (%d sections, %d bytes)\n", outFile, len(secs), len(want))
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}

func writeAtomically(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".notices-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// gather builds every section, in the order of the output.
func gather(root string) ([]section, error) {
	toolchain, err := pinnedToolchain(root)
	if err != nil {
		return nil, err
	}
	env := childEnv(toolchain)

	goroot, err := goEnvGoroot(root, env, toolchain)
	if err != nil {
		return nil, err
	}

	brand, err := brandSection(root)
	if err != nil {
		return nil, err
	}
	secs := []section{brand}

	goFiles, err := readNamed(goroot, "LICENSE", "PATENTS")
	if err != nil {
		return nil, fmt.Errorf("the %s toolchain: %w", toolchain, err)
	}
	secs = append(secs, section{title: "Go standard library and runtime: " + toolchain, files: goFiles})

	mods, err := linkedModules(root, env)
	if err != nil {
		return nil, err
	}
	for _, m := range mods {
		dir := m.Dir
		replaced := ""
		if m.Replace != nil {
			dir = m.Replace.Dir
			replaced = strings.TrimSpace(m.Replace.Path + " " + m.Replace.Version)
		}
		if dir == "" {
			return nil, fmt.Errorf("%s %s is not in the module cache — run go mod download", m.Path, m.Version)
		}
		files, err := licenceFilesOf(dir, m.Path+" "+m.Version)
		if err != nil {
			return nil, err
		}
		secs = append(secs, section{
			title:    "Module: " + m.Path + " " + m.Version,
			replaced: replaced,
			files:    files,
		})
	}

	htmx, err := htmxSection(root)
	if err != nil {
		return nil, err
	}
	secs = append(secs, htmx)

	fonts, err := fontSections(filepath.Join(root, themeRoot))
	if err != nil {
		return nil, err
	}
	return append(secs, fonts...), nil
}

// module is the part of `go list -m -json` this tool reads.
type module struct {
	Path    string
	Version string
	Dir     string
	Replace *struct {
		Path    string
		Version string
		Dir     string
	}
}

// pinnedToolchain returns the toolchain go.mod asks for: its toolchain line, or
// "go" plus its go line.
func pinnedToolchain(root string) (string, error) {
	cmd := exec.Command("go", "mod", "edit", "-json")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("go mod edit -json: %w", err)
	}
	var mod struct{ Go, Toolchain string }
	if err := json.Unmarshal(out, &mod); err != nil {
		return "", err
	}
	if mod.Toolchain != "" {
		return mod.Toolchain, nil
	}
	if mod.Go == "" {
		return "", errors.New("go.mod names neither a toolchain nor a go version")
	}
	return "go" + mod.Go, nil
}

// childEnv is the environment of every go child: the inherited one without the
// variables in scrubbed, then the pinned toolchain, no cgo, and a non-empty
// GOFLAGS so a value in the go env file cannot reach in.
func childEnv(toolchain string) []string {
	env := make([]string, 0, len(os.Environ())+3)
	for _, e := range os.Environ() {
		if k, _, ok := strings.Cut(e, "="); ok && slices.Contains(scrubbed, k) {
			continue
		}
		env = append(env, e)
	}
	return append(env, "CGO_ENABLED=0", "GOTOOLCHAIN="+toolchain, "GOFLAGS=-mod=readonly")
}

func goRun(root string, env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go %s: %w\n%s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// goEnvGoroot asks the pinned toolchain where it lives and refuses to go on if
// the answer is a different Go.
func goEnvGoroot(root string, env []string, toolchain string) (string, error) {
	out, err := goRun(root, env, "env", "GOROOT", "GOVERSION")
	if err != nil {
		return "", err
	}
	lines := strings.Fields(string(out))
	if len(lines) != 2 {
		return "", fmt.Errorf("go env GOROOT GOVERSION: unexpected output %q", out)
	}
	if lines[1] != toolchain {
		return "", fmt.Errorf("asked for %s and got %s; the notices would carry the wrong Go licence", toolchain, lines[1])
	}
	return lines[0], nil
}

// linkedModules lists, sorted by path, every module other than this one that
// ./cmd/holzcloud or its tests link on any of the targets.
func linkedModules(root string, env []string) ([]module, error) {
	set := map[string]bool{}
	for _, t := range targets {
		e := append(slices.Clone(env), "GOOS="+t.goos, "GOARCH="+t.goarch)
		out, err := goRun(root, e, "list", "-deps", "-test",
			"-f", "{{with .Module}}{{if not .Main}}{{.Path}}{{end}}{{end}}", "./cmd/holzcloud")
		if err != nil {
			return nil, fmt.Errorf("%s/%s: %w", t.goos, t.goarch, err)
		}
		for _, p := range strings.Fields(string(out)) {
			if p == ownModule || strings.HasPrefix(p, ownModule+"/") {
				continue
			}
			set[p] = true
		}
	}
	paths := make([]string, 0, len(set))
	for p := range set {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	out, err := goRun(root, env, append([]string{"list", "-m", "-json"}, paths...)...)
	if err != nil {
		return nil, err
	}
	var mods []module
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var m module
		if err := dec.Decode(&m); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list -m -json: %w", err)
		}
		mods = append(mods, m)
	}
	sort.Slice(mods, func(i, j int) bool { return mods[i].Path < mods[j].Path })
	return mods, nil
}

// licenceNameClasses are the prefixes of the files that carry a licence, a
// notice, a patent grant or the name of "the Authors" a BSD notice refers to.
// AUTHORS is in on purpose: "Copyright (c) … The … Authors" is only a sentence
// until that file says who they are.
var licenceNameClasses = []string{"LICENSE", "LICENCE", "COPYING", "NOTICE", "PATENTS", "AUTHORS"}

// licenceTextClasses are the ones that are a licence text proper. A module with
// none of these, however many NOTICE files it has, is refused.
var licenceTextClasses = licenceNameClasses[:3]

func hasPrefixFold(name string, prefixes []string) bool {
	up := strings.ToUpper(name)
	for _, p := range prefixes {
		if strings.HasPrefix(up, p) {
			return true
		}
	}
	return false
}

// licenceFileNames returns, sorted by name, the regular files of dir whose
// names mark them as licence material. Directories are ignored.
func licenceFileNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if hasPrefixFold(e.Name(), licenceNameClasses) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// licenceFilesOf reads the licence material at the root of a module. who names
// the module in the error when it has no licence text at all.
func licenceFilesOf(dir, who string) ([]file, error) {
	names, err := licenceFileNames(dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", who, err)
	}
	hasText := false
	for _, n := range names {
		if hasPrefixFold(n, licenceTextClasses) {
			hasText = true
		}
	}
	if !hasText {
		return nil, fmt.Errorf("%s has no licence file at its module root — verify its licence at the source before linking it", who)
	}
	return readFiles(dir, names)
}

// readNamed reads exactly the named files of dir; each must exist.
func readNamed(dir string, names ...string) ([]file, error) {
	return readFiles(dir, names)
}

func readFiles(dir string, names []string) ([]file, error) {
	files := make([]file, 0, len(names))
	for _, n := range names {
		data, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return nil, err
		}
		files = append(files, file{name: n, data: data})
	}
	return files, nil
}

// brandSection is the licence of the program's own name and mark, read as it
// lies under LICENSES/.
func brandSection(root string) (section, error) {
	data, err := os.ReadFile(filepath.Join(root, brandLicence))
	if err != nil {
		return section{}, fmt.Errorf("the licence of the name and the mark is missing: %w", err)
	}
	return section{
		title: "Name and mark of " + branding.ProductName + ": LicenseRef-holzcloud-Brand",
		files: []file{{name: filepath.Base(brandLicence), data: data}},
	}, nil
}

var htmxVersion = regexp.MustCompile(`version:"(\d+\.\d+\.\d+)"`)

// htmxSection is htmx's own LICENSE, headed with the version the vendored
// script says it is.
func htmxSection(root string) (section, error) {
	js, err := os.ReadFile(filepath.Join(root, htmxJS))
	if err != nil {
		return section{}, err
	}
	m := htmxVersion.FindSubmatch(js)
	if m == nil {
		return section{}, fmt.Errorf("%s carries no version:\"x.y.z\" marker", htmxJS)
	}
	data, err := os.ReadFile(filepath.Join(root, htmxLicence))
	if err != nil {
		return section{}, fmt.Errorf("htmx's licence text is missing: %w", err)
	}
	return section{
		title: fmt.Sprintf("htmx: %s (%s)", m[1], htmxJS),
		files: []file{{name: filepath.Base(htmxLicence), data: data}},
	}, nil
}

var fontExtensions = []string{".woff", ".woff2", ".ttf"}

// fontCopy is one OFL file as found beside one theme's fonts.
type fontCopy struct {
	theme string
	path  string
	data  []byte
}

// fontSections reads every theme's fonts/ directory and returns one section for
// each distinct OFL file name, sorted by that name. Copies of one name must be
// identical, and a theme that ships a font without one is refused.
func fontSections(themes string) ([]section, error) {
	entries, err := os.ReadDir(themes)
	if err != nil {
		return nil, err
	}
	byName := map[string][]fontCopy{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		dir := filepath.Join(themes, e.Name(), "fonts")
		items, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		hasFont, hasOFL := false, false
		for _, it := range items {
			if it.IsDir() {
				continue
			}
			name := it.Name()
			if slices.Contains(fontExtensions, strings.ToLower(filepath.Ext(name))) {
				hasFont = true
			}
			if strings.HasPrefix(name, "OFL-") && strings.HasSuffix(name, ".txt") {
				hasOFL = true
				data, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil {
					return nil, err
				}
				byName[name] = append(byName[name], fontCopy{theme: e.Name(), path: filepath.Join(dir, name), data: data})
			}
		}
		if hasFont && !hasOFL {
			return nil, fmt.Errorf("%s ships a font and no OFL-*.txt beside it; the licence text has to travel with every copy of a font", dir)
		}
	}

	names := make([]string, 0, len(byName))
	for n := range byName {
		names = append(names, n)
	}
	sort.Strings(names)

	var secs []section
	for _, n := range names {
		copies := byName[n]
		for _, c := range copies[1:] {
			if !bytes.Equal(c.data, copies[0].data) {
				return nil, fmt.Errorf("%s and %s differ; the copies of one licence text have to be identical", copies[0].path, c.path)
			}
		}
		themes := make([]string, len(copies))
		for i, c := range copies {
			themes[i] = c.theme
		}
		sort.Strings(themes)
		secs = append(secs, section{
			title: fmt.Sprintf("Font licence: %s (themes: %s)", n, strings.Join(themes, ", ")),
			files: []file{{name: n, data: copies[0].data}},
		})
	}
	return secs, nil
}

const preamble = `Third-party notices
===================

` + branding.ProductName + ` itself is licensed under the GNU Affero General Public License
version 3 only (AGPL-3.0-only), with additional terms under its section 7 that
NOTICE states; the source, LICENSE and NOTICE are in the repository.

Its name and its mark are not under the AGPL. They are under
LicenseRef-holzcloud-Brand, whose text is the first section below.

The other sections reproduce, verbatim, the licence, notice, patent and author
files of everything this program contains that others wrote: the Go standard
library and runtime, the Go modules linked into the binary, htmx, and the fonts
of the shipped themes.

Generated by go run ./tools/licenses. Do not edit by hand.

`

var (
	heavy = strings.Repeat("=", 80)
	light = strings.Repeat("-", 80)
)

// render lays the sections out. The bytes of every file go in unchanged; a
// newline is added after a file only if it does not end in one, and one empty
// line follows each file.
func render(secs []section) []byte {
	var b bytes.Buffer
	b.WriteString(preamble)
	for _, s := range secs {
		b.WriteString(heavy + "\n")
		b.WriteString(s.title + "\n")
		if s.replaced != "" {
			b.WriteString("Replaced by: " + s.replaced + "\n")
		}
		for _, f := range s.files {
			b.WriteString("File: " + f.name + "\n")
			b.WriteString(light + "\n")
			b.Write(f.data)
			if len(f.data) == 0 || f.data[len(f.data)-1] != '\n' {
				b.WriteByte('\n')
			}
			b.WriteByte('\n')
		}
	}
	return b.Bytes()
}
