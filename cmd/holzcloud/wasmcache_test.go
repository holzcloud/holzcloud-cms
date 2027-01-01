// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"testing"
)

// runMainVariable makes the test binary run as the program itself, for a test
// that needs a process of its own.
const runMainVariable = "HOLZCLOUD_TEST_MAIN"

// TestMain points the plugin runtime at a shared on-disk compile cache, so the
// shipped modules are compiled once per machine and not once per test.
func TestMain(m *testing.M) {
	if os.Getenv(runMainVariable) == "1" {
		main()
		os.Exit(0)
	}
	if os.Getenv("HOLZCLOUD_WASM_CACHE") == "" {
		if dir, err := os.UserCacheDir(); err == nil {
			os.Setenv("HOLZCLOUD_WASM_CACHE", filepath.Join(dir, "holzcloud-test", "wasm"))
		}
	}
	os.Exit(m.Run())
}
