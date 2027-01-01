// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestUserSSOResetsTheRememberedIdentity(t *testing.T) {
	ctx := context.Background()
	const issuer = "https://auth.example.org/"

	// pinned is a database in which both accounts are linked and remembered.
	pinned := func(t *testing.T) passwdFixture {
		t.Helper()
		f := newPasswdFixture(t)
		for id, name := range map[int64]string{f.owner: "owner", f.other: "other"} {
			if err := f.store.LinkSSO(ctx, id, name); err != nil {
				t.Fatal(err)
			}
			if _, err := f.store.PinSSOSubject(ctx, id, issuer, "sub-"+name); err != nil {
				t.Fatal(err)
			}
		}
		return f
	}
	remembered := func(t *testing.T, f passwdFixture, subject string) bool {
		t.Helper()
		u, err := f.store.GetBySSOSubject(ctx, issuer, subject)
		if err != nil {
			t.Fatal(err)
		}
		return u != nil
	}
	linked := func(t *testing.T, f passwdFixture, id int64) string {
		t.Helper()
		name, err := f.store.LinkedIdentity(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	run := func(f passwdFixture, args ...string) (string, error) {
		var out bytes.Buffer
		err := cmdUserSSO(ctx, f.store, args, &out)
		return out.String(), err
	}

	t.Run("one account", func(t *testing.T) {
		f := pinned(t)
		out, err := run(f, "-email", "owner@example.com", "-reset-subject")
		if err != nil {
			t.Fatal(err)
		}
		if remembered(t, f, "sub-owner") || !remembered(t, f, "sub-other") {
			t.Error("the reset did not forget exactly the named account")
		}
		if linked(t, f, f.owner) != "owner" {
			t.Error("the reset removed the link")
		}
		if !strings.Contains(out, "next OpenID Connect sign-in") {
			t.Errorf("the answer does not say what happens next: %q", out)
		}
	})

	t.Run("all accounts", func(t *testing.T) {
		f := pinned(t)
		out, err := run(f, "-all", "-reset-subject")
		if err != nil {
			t.Fatal(err)
		}
		if remembered(t, f, "sub-owner") || remembered(t, f, "sub-other") {
			t.Error("an identity is still remembered")
		}
		if !strings.Contains(out, "2 account(s)") || !strings.Contains(out, "next OpenID Connect sign-in") {
			t.Errorf("the answer names no count or nothing about what happens next: %q", out)
		}
	})

	t.Run("refused combinations change nothing", func(t *testing.T) {
		f := pinned(t)
		for _, args := range [][]string{
			{"-all"},
			{"-all", "-email", "owner@example.com"},
			{"-all", "-email", "owner@example.com", "-reset-subject"},
			{"-all", "-unlink"},
			{"-email", "owner@example.com", "-reset-subject", "-username", "somebody"},
			{"-email", "owner@example.com", "-reset-subject", "-unlink"},
			{"-reset-subject"},
		} {
			if _, err := run(f, args...); err == nil {
				t.Errorf("%v was accepted", args)
			}
		}
		if !remembered(t, f, "sub-owner") || !remembered(t, f, "sub-other") ||
			linked(t, f, f.owner) != "owner" || linked(t, f, f.other) != "other" {
			t.Error("a refused command changed something")
		}
	})

	t.Run("linking and unlinking", func(t *testing.T) {
		f := pinned(t)
		if _, err := run(f, "-email", "owner@example.com", "-username", "renamed"); err != nil {
			t.Fatal(err)
		}
		if linked(t, f, f.owner) != "renamed" || remembered(t, f, "sub-owner") {
			t.Error("linking did not set the name and forget the identity")
		}
		if _, err := run(f, "-email", "other@example.com", "-unlink"); err != nil {
			t.Fatal(err)
		}
		if linked(t, f, f.other) != "" || remembered(t, f, "sub-other") {
			t.Error("unlinking left the link or the identity")
		}
	})
}
