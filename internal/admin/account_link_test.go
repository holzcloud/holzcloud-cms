// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"

	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/user"
)

// One reset link submitted several times at once sets one password: the one of
// the request that is told it worked. Every other request is told the link no
// longer works.
func TestConcurrentSubmissionsOfOneResetLinkSetOnePassword(t *testing.T) {
	h, sm, _, admin := userAdmin(t)
	ctx := context.Background()
	// Slow enough that every request has passed the first look at the link
	// before any of them is done hashing.
	h.users.Params = auth.Argon2Params{Memory: 32 * 1024, Iterations: 1, Parallelism: 1, SaltLength: 16, KeyLength: 32}

	secret, _, err := h.users.IssueToken(ctx, admin, user.PurposeReset)
	if err != nil {
		t.Fatalf("IssueToken: %v", err)
	}
	handle := h.HandleSetPassword(user.PurposeReset)

	const racers = 8
	var start, done sync.WaitGroup
	start.Add(1)
	codes := make([]int, racers)
	for i := range racers {
		password := fmt.Sprintf("password number %d", i)
		req := postForm("/admin/reset/"+secret,
			url.Values{"password": {password}, "password_confirm": {password}},
			map[string]string{"token": secret})
		done.Add(1)
		go func() {
			defer done.Done()
			start.Wait()
			rec := httptest.NewRecorder()
			sm.LoadAndSave(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := handle(w, r); err != nil {
					t.Errorf("HandleSetPassword: %v", err)
				}
			})).ServeHTTP(rec, req)
			codes[i] = rec.Code
		}()
	}
	start.Done()
	done.Wait()

	winner, winners := -1, 0
	for i, code := range codes {
		switch code {
		case http.StatusSeeOther:
			winner = i
			winners++
		case http.StatusGone:
		default:
			t.Errorf("request %d answered %d, want 303 or 410", i, code)
		}
	}
	if winners != 1 {
		t.Fatalf("%d requests were told the password was set, want exactly 1", winners)
	}
	u, err := h.users.GetByID(ctx, admin)
	if err != nil {
		t.Fatalf("read the account: %v", err)
	}
	ok, err := auth.VerifyPassword(fmt.Sprintf("password number %d", winner), u.Password)
	if err != nil || !ok {
		t.Errorf("the stored password is not the one of the request that succeeded (%v)", err)
	}
}
