// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"strings"
	"testing"
)

func TestInsertKeepsTheFirstLine(t *testing.T) {
	for _, first := range []string{"#!/bin/sh\n", "# syntax=docker/dockerfile:1\n", "<!doctype html>\n", "---\nname: x\n---\n"} {
		got := insert(first+"rest\n", "H\n")
		if got != first+"H\nrest\n" {
			t.Errorf("insert(%q) = %q", first, got)
		}
	}
}

func TestAHeaderIsRecognised(t *testing.T) {
	for _, p := range []string{"a.go", "a.sql", "a.css", "a.html", "a.md", "a.yml", "Dockerfile"} {
		h, ok := header(p, "")
		if !ok || !has(h) || strings.TrimSpace(h) == "" {
			t.Errorf("%s: header %q, ok %v", p, h, ok)
		}
	}
	if _, ok := header("a.unknown", ""); ok {
		t.Error("an unknown kind got a header")
	}
}

func TestPlainTextFilesAreExempt(t *testing.T) {
	for _, p := range []string{"LICENSE", "NOTICE"} {
		if !exempt(p) {
			t.Errorf("%s: not exempt, and it has no comment form for a header", p)
		}
	}
}
