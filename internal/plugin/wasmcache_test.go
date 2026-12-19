// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points the plugin runtime at a shared on-disk compile cache, so the
// shipped modules are compiled once per machine and not once per test.
func TestMain(m *testing.M) {
	if os.Getenv("HOLZCLOUD_WASM_CACHE") == "" {
		if dir, err := os.UserCacheDir(); err == nil {
			os.Setenv("HOLZCLOUD_WASM_CACHE", filepath.Join(dir, "holzcloud-test", "wasm"))
		}
	}
	os.Exit(m.Run())
}
