// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The image is the one deployment where loopback is never the right address.
//
// Since 1.10 the process binds 127.0.0.1 unless HOLZCLOUD_LISTEN says
// otherwise, which is right for the documented host install with Caddy beside
// it. Inside a container it is wrong without exception: the container is its
// own network namespace, and a published port, a Kubernetes Service and the
// kubelet's probes all arrive on the pod's address and find nobody listening.
// The container starts, logs nothing wrong and answers no request.
//
// DEPLOY.md told operators to set the variable. The cluster this project runs
// on did not, and Renovate merges a new image of this repository without a
// review — so the release would have taken the site down on its own.
//
// Only the runtime stage counts: an ENV in the build stage never reaches the
// image that runs.
func TestTheImageListensOnItsOwnNamespace(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile"))
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	env := runtimeEnv(string(b))

	if got, ok := env["HOLZCLOUD_LISTEN"]; !ok || got != "0.0.0.0" {
		t.Errorf("the runtime stage sets HOLZCLOUD_LISTEN=%q (present: %v), want 0.0.0.0 — "+
			"without it the container binds loopback inside its own namespace and answers nobody", got, ok)
	}
	// The control: the stage parser does find the settings that are there, or
	// a parser that finds nothing would pass the check above by failing it for
	// the wrong reason and the check below would say so.
	if got := env["HOLZCLOUD_PORT"]; got != "8080" {
		t.Errorf("the runtime stage sets HOLZCLOUD_PORT=%q, want 8080 — the port the image exposes", got)
	}
}

// The runtime stage redistributes Debian packages, and their licences were
// checked for exactly one set of bytes: the digest in the FROM line, written
// down in the section "Das Basis-Image" of assets/VENDOR.md. A new digest can
// carry other packages, versions or licence texts, so it must not arrive
// without that check being repeated — Dependabot proposes it as a pull request
// that nothing else would stop.
func TestTheBaseImageDigestIsTheCheckedOne(t *testing.T) {
	dockerfile, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile"))
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	ref := runtimeBase(string(dockerfile))
	_, digest, ok := strings.Cut(ref, "@sha256:")
	if !ok || len(digest) != 64 {
		t.Fatalf("the runtime stage is built FROM %q, which names no sha256 digest", ref)
	}
	vendor, err := os.ReadFile(filepath.Join("assets", "VENDOR.md"))
	if err != nil {
		t.Fatalf("read VENDOR.md: %v", err)
	}
	_, section, ok := strings.Cut(string(vendor), "\n## Das Basis-Image\n")
	if !ok {
		t.Fatal(`assets/VENDOR.md has no section "Das Basis-Image"`)
	}
	section, _, _ = strings.Cut(section, "\n## ")
	if !strings.Contains(section, "sha256:"+digest) {
		t.Errorf("the runtime image sha256:%s is not the one checked in assets/VENDOR.md. "+
			"Repeat the two-source licence check described in the section \"Das Basis-Image\" "+
			"and update its table and digest in the same change.", digest)
	}
}

// Whoever pulls the image receives the program and nothing else of the
// repository, so the program's licence, NOTICE (copyright holder, additional
// terms) and the licence of its name and mark have to lie in the image itself.
func TestTheImageCopiesItsLicences(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "Dockerfile"))
	if err != nil {
		t.Fatalf("read Dockerfile: %v", err)
	}
	// The sources of every COPY from the build context in the last stage,
	// with the destination of each.
	copied := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(string(b), "\\\n", " "), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && strings.EqualFold(fields[0], "FROM") {
			copied = map[string]string{}
		}
		if len(fields) < 3 || !strings.EqualFold(fields[0], "COPY") || strings.HasPrefix(fields[1], "--") {
			continue
		}
		for _, source := range fields[1 : len(fields)-1] {
			copied[source] = fields[len(fields)-1]
		}
	}
	for source, want := range map[string]string{
		"LICENSE": "/",
		"NOTICE":  "/",
		"LICENSES/LicenseRef-holzcloud-Brand.txt": "/LICENSES/LicenseRef-holzcloud-Brand.txt",
	} {
		if got := copied[source]; got != want {
			t.Errorf("the runtime stage copies %s to %q, want %q", source, got, want)
		}
	}
}

// runtimeBase returns the image named by the last FROM line.
func runtimeBase(dockerfile string) string {
	ref := ""
	for _, line := range strings.Split(dockerfile, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 || !strings.EqualFold(fields[0], "FROM") {
			continue
		}
		for _, field := range fields[1:] {
			if !strings.HasPrefix(field, "--") {
				ref = field
				break
			}
		}
	}
	return ref
}

// runtimeEnv joins continued lines and collects the KEY=VALUE pairs of every
// ENV instruction after the last FROM.
func runtimeEnv(dockerfile string) map[string]string {
	joined := strings.ReplaceAll(dockerfile, "\\\n", " ")
	var stage []string
	for _, line := range strings.Split(joined, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToUpper(trimmed), "FROM ") {
			stage = nil
			continue
		}
		stage = append(stage, trimmed)
	}
	env := map[string]string{}
	for _, line := range stage {
		if !strings.HasPrefix(strings.ToUpper(line), "ENV ") {
			continue
		}
		for _, field := range strings.Fields(line[len("ENV "):]) {
			if key, value, ok := strings.Cut(field, "="); ok {
				env[key] = strings.Trim(value, `"`)
			}
		}
	}
	return env
}
