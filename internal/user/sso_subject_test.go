// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package user

import (
	"context"
	"errors"
	"testing"
)

func TestPinSSOSubjectKeepsTheFirstIdentity(t *testing.T) {
	s, first := newTestStore(t)
	ctx := context.Background()
	second := seedUser(t, s, "second@test", RoleEditor)
	const issuer = "https://auth.example.org/"

	pin := func(id int64, issuer, subject string) (bool, error) {
		return s.PinSSOSubject(ctx, id, issuer, subject)
	}
	if pinned, err := pin(first, issuer, "one"); err != nil || !pinned {
		t.Fatalf("first pin = %v, %v", pinned, err)
	}
	if pinned, err := pin(first, issuer, "one"); err != nil || pinned {
		t.Errorf("the same pair again = %v, %v, want false and no error", pinned, err)
	}
	for name, tc := range map[string]struct {
		id              int64
		issuer, subject string
	}{
		"another sub":                  {first, issuer, "two"},
		"another issuer":               {first, "https://other.example.org/", "one"},
		"a pair another account holds": {second, issuer, "one"},
	} {
		if _, err := pin(tc.id, tc.issuer, tc.subject); !errors.Is(err, ErrSSOSubjectMismatch) {
			t.Errorf("%s: %v, want ErrSSOSubjectMismatch", name, err)
		}
	}
	for _, empty := range [][2]string{{"", "one"}, {issuer, ""}} {
		if _, err := pin(second, empty[0], empty[1]); err == nil {
			t.Errorf("an empty value was pinned: %q", empty)
		}
		if u, err := s.GetBySSOSubject(ctx, empty[0], empty[1]); err != nil || u != nil {
			t.Errorf("GetBySSOSubject(%q) = %v, %v, want nothing", empty, u, err)
		}
	}

	if u, err := s.GetBySSOSubject(ctx, issuer, "one"); err != nil || u == nil || u.ID != first {
		t.Errorf("GetBySSOSubject = %+v, %v, want account %d", u, err, first)
	}
	if u, err := s.GetBySSOSubject(ctx, issuer, "ONE"); err != nil || u != nil {
		t.Errorf("GetBySSOSubject compares loosely: %+v, %v", u, err)
	}

	if reset, err := s.ResetSSOSubject(ctx, first); err != nil || !reset {
		t.Errorf("ResetSSOSubject = %v, %v", reset, err)
	}
	if reset, err := s.ResetSSOSubject(ctx, first); err != nil || reset {
		t.Errorf("ResetSSOSubject with nothing pinned = %v, %v", reset, err)
	}
	for id, subject := range map[int64]string{first: "a", second: "b"} {
		if _, err := pin(id, issuer, subject); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := s.ResetAllSSOSubjects(ctx); err != nil || n != 2 {
		t.Errorf("ResetAllSSOSubjects = %d, %v, want 2", n, err)
	}
	for _, link := range []func() error{
		func() error { return s.LinkSSO(ctx, first, "name") },
		func() error { return s.LinkSSO(ctx, first, "") },
		func() error { return s.LinkProvisioned(ctx, first, "name") },
	} {
		if _, err := pin(first, issuer, "a"); err != nil {
			t.Fatal(err)
		}
		if err := link(); err != nil {
			t.Fatal(err)
		}
		if u, err := s.GetBySSOSubject(ctx, issuer, "a"); err != nil || u != nil {
			t.Errorf("linking or unlinking kept the pinned identity: %+v, %v", u, err)
		}
	}
}
