// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package config_test

import (
	"strings"
	"testing"
)

func TestTheAdminHostIsSpelledLikeAWebsiteDomain(t *testing.T) {
	for raw, want := range map[string]string{
		"":                                    "",
		"Admin.Example.CH.":                   "admin.example.ch",
		"https://admin.example.ch:8443/admin": "admin.example.ch",
		"café.example":                        "xn--caf-dma.example",
	} {
		t.Setenv("HOLZCLOUD_ADMIN_HOST", raw)
		cfg, err := loadWith(t, map[string]string{})
		if err != nil {
			t.Errorf("%q: %v", raw, err)
			continue
		}
		if cfg.AdminHost != want {
			t.Errorf("%q gave %q, want %q", raw, cfg.AdminHost, want)
		}
	}
}

func TestAnAdminHostThatIsNoHostNameStopsTheStart(t *testing.T) {
	for _, raw := range []string{"exa mple", "[::1]"} {
		t.Setenv("HOLZCLOUD_ADMIN_HOST", raw)
		_, err := loadWith(t, map[string]string{})
		if err == nil || !strings.Contains(err.Error(), "HOLZCLOUD_ADMIN_HOST") {
			t.Errorf("%q: error %v does not name HOLZCLOUD_ADMIN_HOST", raw, err)
		}
	}
}

func TestTheAdminHostMustMatchTheOIDCRedirectHost(t *testing.T) {
	env := oidcEnv(t)
	env["HOLZCLOUD_OIDC_REDIRECT_URL"] = "https://admin.example.ch/admin/oidc/callback"

	t.Setenv("HOLZCLOUD_ADMIN_HOST", "admin.example.ch")
	if _, err := loadWith(t, env); err != nil {
		t.Errorf("a matching admin host was refused: %v", err)
	}

	t.Setenv("HOLZCLOUD_ADMIN_HOST", "other.example.ch")
	_, err := loadWith(t, env)
	if err == nil {
		t.Fatal("a contradicting admin host loaded")
	}
	for _, want := range []string{"HOLZCLOUD_ADMIN_HOST", "HOLZCLOUD_OIDC_REDIRECT_URL",
		"other.example.ch", "admin.example.ch", "unset HOLZCLOUD_ADMIN_HOST"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal %q does not contain %q", err, want)
		}
	}

	// No admin host: nothing new is checked.
	t.Setenv("HOLZCLOUD_ADMIN_HOST", "")
	if _, err := loadWith(t, env); err != nil {
		t.Errorf("OIDC without an admin host: %v", err)
	}

	// OIDC off: a redirect URL in the environment is not looked at.
	t.Setenv("HOLZCLOUD_ADMIN_HOST", "other.example.ch")
	off := map[string]string{"HOLZCLOUD_OIDC_REDIRECT_URL": "https://admin.example.ch/admin/oidc/callback"}
	if _, err := loadWith(t, off); err != nil {
		t.Errorf("OIDC off with a redirect URL in the environment: %v", err)
	}
}

func TestLogValueCarriesTheAdminHost(t *testing.T) {
	t.Setenv("HOLZCLOUD_ADMIN_HOST", "admin.example.ch")
	cfg, err := loadWith(t, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if out := cfg.LogValue().String(); !strings.Contains(out, "admin_host=admin.example.ch") {
		t.Errorf("admin_host is missing: %s", out)
	}
}
