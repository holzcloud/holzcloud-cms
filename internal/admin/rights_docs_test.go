// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/user"
)

// The table under "Rights per person" in docs/security.md is what an operator
// reads before unticking a website, so it says what the form does.
func TestRightsTableSaysWhatNoTickMeans(t *testing.T) {
	req := postForm("/admin/users/1/edit", url.Values{}, nil)
	if err := req.ParseForm(); err != nil {
		t.Fatal(err)
	}
	rights := rightsFromForm(req, user.RoleEditor)
	if !rights.Limited() || rights.MayUse(1) {
		t.Fatalf("a form with no website ticked gives %+v, want limited rights that open no website", rights)
	}

	doc, err := os.ReadFile("../../docs/security.md")
	if err != nil {
		t.Fatal(err)
	}
	row := ""
	for _, line := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(line, "| **Websites** |") {
			row = line
		}
	}
	if row == "" {
		t.Fatal("docs/security.md has no Websites row under Rights per person")
	}
	if !strings.Contains(row, "Nothing ticked: none.") {
		t.Errorf("the Websites row does not say that no tick opens no website: %q", row)
	}
}
