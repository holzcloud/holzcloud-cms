// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package ai

import (
	"strings"
	"testing"
)

// An assistant acts on the description. Since cancelling returns the goods, a
// text saying otherwise makes it count the same pieces twice.
func TestSetOrderStatusSaysThatCancellingRestocks(t *testing.T) {
	got := setOrderStatus(Deps{}).Description
	for _, want := range []string{
		"back into stock", "do not add them with update_product", "fail when there are not enough",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("description lacks %q: %s", want, got)
		}
	}
	if strings.Contains(got, "restock anything") {
		t.Errorf("description still denies the restock: %s", got)
	}
}
