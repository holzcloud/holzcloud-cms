// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

// Command screenshots retakes the pictures in docs/screenshots. After a release:
//
//	go run ./tools/screenshots                 # the ten pictures of the repository
//	go run ./tools/screenshots -web /tmp/web   # and the three only the website uses
//
// It builds the binary with the newest release tag as its version, seeds a demo
// website (sites/beispiel plus demo.json and drawn pictures) into a temporary directory,
// serves it on a free localhost port and photographs it with an installed
// Chrome or Chromium, driven over the DevTools pipe. The server and the browser
// it started are stopped and the temporary directory is removed afterwards;
// ./data is never touched. Nothing is written unless every picture succeeded.
//
// -chrome (or the CHROME environment variable) names the browser where it is
// not in its usual place, -version overrides the version the binary reports.
// Unix only: the pipe is handed to the browser as file descriptors 3 and 4.
//
// The committed pictures were taken on macOS. Elsewhere the system fonts differ.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	out := flag.String("out", "docs/screenshots", "directory for the repository's pictures, relative to the repository root")
	web := flag.String("web", "", "also write the website-only pictures into this directory")
	chrome := flag.String("chrome", os.Getenv("CHROME"), "path of Chrome or Chromium")
	version := flag.String("version", "", "version built into the binary (default: the newest release tag)")
	flag.Parse()
	slog.SetLogLoggerLevel(slog.LevelWarn) // not a line per migration

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *out, *web, *chrome, *version); err != nil {
		fmt.Fprintln(os.Stderr, "screenshots:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, out, web, chrome, version string) error {
	root, err := git(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(out) {
		out = filepath.Join(root, out)
	}
	if version == "" {
		// The newest tag and not the full description: the pictures show a
		// release, also when they are taken a few commits after it.
		if version, err = git(ctx, "describe", "--tags", "--abbrev=0"); err != nil {
			return err
		}
	}
	commit, err := git(ctx, "rev-parse", "--short", "HEAD")
	if err != nil {
		return err
	}
	if chrome, err = findChrome(chrome); err != nil {
		return err
	}

	tmp, err := os.MkdirTemp("", "holzcloud-screenshots-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	bin := filepath.Join(tmp, "holzcloud")
	fmt.Println("building", version)
	build := exec.CommandContext(ctx, "go", "build", "-trimpath",
		"-ldflags=-s -w -X main.Version="+version+" -X main.Commit="+commit, "-o", bin, "./cmd/holzcloud")
	build.Dir = root
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	build.Stdout, build.Stderr = os.Stdout, os.Stderr
	if err := build.Run(); err != nil {
		return fmt.Errorf("build: %w", err)
	}

	dataDir := filepath.Join(tmp, "data")
	demo, err := seed(ctx, filepath.Join(root, "sites", "beispiel"), dataDir, time.Now())
	if err != nil {
		return fmt.Errorf("seed: %w", err)
	}
	defer demo.db.Close()

	port, err := freePort()
	if err != nil {
		return err
	}
	stopServer, err := serve(ctx, bin, dataDir, port)
	if err != nil {
		return err
	}
	defer stopServer()

	browser, err := startChrome(ctx, chrome, filepath.Join(tmp, "profile"))
	if err != nil {
		return err
	}
	defer browser.close()

	shots := filepath.Join(tmp, "shots")
	if err := os.MkdirAll(shots, 0o755); err != nil {
		return err
	}
	s := &studio{browser: browser, demo: demo, port: port, version: version, dir: shots}
	if err := s.login(); err != nil {
		return fmt.Errorf("sign in: %w", err)
	}
	names, err := s.repository()
	if err != nil {
		return err
	}
	var webNames []string
	if web != "" {
		if webNames, err = s.website(ctx); err != nil {
			return err
		}
	}
	if err := publish(shots, out, names); err != nil {
		return err
	}
	if web != "" {
		return publish(shots, web, webNames)
	}
	return nil
}

func publish(from, to string, names []string) error {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	for _, n := range names {
		b, err := os.ReadFile(filepath.Join(from, n))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(to, n), b, 0o644); err != nil {
			return err
		}
		fmt.Println("wrote", filepath.Join(to, n))
	}
	return nil
}

func git(ctx context.Context, args ...string) (string, error) {
	b, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(b)), nil
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// serve starts the built binary and waits until it answers. None of the
// caller's HOLZCLOUD_ settings reach it: a data directory, a mail server or a
// payment key from the shell must not end up in a throwaway server.
func serve(ctx context.Context, bin, dataDir string, port int) (func(), error) {
	cmd := exec.CommandContext(ctx, bin)
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "HOLZCLOUD_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "HOLZCLOUD_DATA_DIR="+dataDir, "HOLZCLOUD_LISTEN=127.0.0.1",
		fmt.Sprintf("HOLZCLOUD_PORT=%d", port), "HOLZCLOUD_SECURE=false")
	cmd.Dir = filepath.Dir(dataDir)
	var log strings.Builder
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	stop := func() {
		_ = cmd.Process.Signal(os.Interrupt)
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	url := fmt.Sprintf("http://127.0.0.1:%d/admin/login", port)
	for range 150 {
		select {
		case err := <-done:
			return nil, fmt.Errorf("the server ended: %v\n%s", err, log.String())
		case <-time.After(200 * time.Millisecond):
		}
		resp, err := http.Get(url)
		if err == nil {
			resp.Body.Close()
			return stop, nil
		}
	}
	stop()
	return nil, errors.New("the server did not answer within 30 seconds")
}
