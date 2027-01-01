// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/bundle"
	"github.com/holzcloud/holzcloud-cms/internal/config"
)

// A website archive the importer would accept is not refused at the upload.
func TestTheImportUploadTakesWhatTheImporterUnpacks(t *testing.T) {
	for _, c := range []struct {
		media, want int64
	}{
		{5 << 20, bundle.MaxUnpackedBytes},
		{200 << 20, 2000 << 20},
	} {
		h := &Handler{cfg: &config.Config{MaxMediaSize: c.media}}
		if got := h.bundleUploadLimit(); got != c.want {
			t.Errorf("media limit %d: import limit %d, want %d", c.media, got, c.want)
		}
	}
}
