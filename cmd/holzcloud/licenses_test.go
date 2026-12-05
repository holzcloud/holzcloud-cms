// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/licenses"
)

const regenerate = "run GOTOOLCHAIN=go1.26.11 go run ./tools/licenses and commit the result"

// TestEveryLinkedModuleIsInTheNotices holds the binary to what it carries: a
// module in the build information of this test binary without its licence text
// in the embedded notices is a redistribution without the notice the licence
// asks for. It reads the build info, not go.mod, because a module that go.mod
// lists and nothing links does not belong in the notices, and one that is
// linked does, whatever go.mod says.
func TestEveryLinkedModuleIsInTheNotices(t *testing.T) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("this binary carries no build information, so the notices cannot be checked against it")
	}
	notices := licenses.Text()

	checked := 0
	for _, dep := range info.Deps {
		if strings.HasPrefix(dep.Path, "github.com/holzcloud/holzcloud-cms") {
			continue
		}
		checked++
		line := "Module: " + dep.Path + " " + dep.Version
		if !containsLine(notices, line) {
			t.Errorf("the notices have no %q line; %s", line, regenerate)
		}
	}
	if checked < 20 {
		t.Fatalf("only %d dependencies found in the build info; the check is not looking at the right thing", checked)
	}
}

func TestTheNoticesCarryGoHtmxAndTheFonts(t *testing.T) {
	notices := licenses.Text()
	for _, want := range []string{
		"Go standard library and runtime: ",
		"Zero-Clause BSD",
		"Copyright 2018 The Manrope Project Authors",
		"Copyright 2020 The JetBrains Mono Project Authors",
		"Copyright 2020-2023 wazero authors",
	} {
		if !strings.Contains(notices, want) {
			t.Errorf("the notices do not contain %q; %s", want, regenerate)
		}
	}
}

// The binary embeds the mark of the program (the admin's icon and tab symbol),
// so it carries the licence of the mark the way it carries everybody else's.
func TestTheNoticesCarryTheBrandLicence(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("..", "..", "LICENSES", "LicenseRef-holzcloud-Brand.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if len(text) == 0 || !strings.Contains(licenses.Text(), string(text)) {
		t.Errorf("the notices do not contain the brand licence verbatim; %s", regenerate)
	}
}

func TestTheLicensesCommandPrintsTheNotices(t *testing.T) {
	var buf bytes.Buffer
	if err := cmdLicenses(&buf); err != nil {
		t.Fatal(err)
	}
	if buf.String() != licenses.Text() {
		t.Fatal("holzcloud licenses does not print the embedded notices unchanged")
	}
}

func containsLine(text, line string) bool {
	for _, l := range strings.Split(text, "\n") {
		if l == line {
			return true
		}
	}
	return false
}
