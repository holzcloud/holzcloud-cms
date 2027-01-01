// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"net/http"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/activity"
	"github.com/holzcloud/holzcloud-cms/internal/auth"
	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// hasUsers returns true if any users exist in the database.
func hasUsers(ctx context.Context, database *db.DB) (bool, error) {
	var count int
	err := database.Read.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count)
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// HasUsers is the exported version for use in the setup guard middleware.
func HasUsers(ctx context.Context, database *db.DB) (bool, error) {
	return hasUsers(ctx, database)
}

// HandleSetupForm renders the setup page if no users exist.
func (h *Handler) HandleSetupForm(w http.ResponseWriter, r *http.Request) error {
	exists, err := hasUsers(r.Context(), h.db)
	if err != nil {
		return err
	}
	if exists {
		http.NotFound(w, r)
		return nil
	}
	data := web.NewLayoutData(r, h.sm, "Setup")
	return web.RenderAdmin(w, h.templates, r, "setup", data)
}

// HandleSetup processes the initial admin account creation.
func (h *Handler) HandleSetup(w http.ResponseWriter, r *http.Request) error {
	exists, err := hasUsers(r.Context(), h.db)
	if err != nil {
		return err
	}
	if exists {
		http.NotFound(w, r)
		return nil
	}

	if err := r.ParseForm(); err != nil {
		return err
	}

	email := strings.TrimSpace(r.FormValue("email"))
	password := r.FormValue("password")
	passwordConfirm := r.FormValue("password_confirm")

	// Validate
	if email == "" {
		web.SetFlashError(h.sm, r.Context(), "Please give an email address")
		http.Redirect(w, r, "/admin/setup", http.StatusSeeOther)
		return nil
	}
	if len(password) < auth.MinPasswordLength {
		web.SetFlashError(h.sm, r.Context(),
			web.Titlef(r, "Password must be at least %d characters", auth.MinPasswordLength))
		http.Redirect(w, r, "/admin/setup", http.StatusSeeOther)
		return nil
	}
	if password != passwordConfirm {
		web.SetFlashError(h.sm, r.Context(), "The passwords do not match")
		http.Redirect(w, r, "/admin/setup", http.StatusSeeOther)
		return nil
	}

	hash, err := auth.HashPassword(password, h.argon2Params)
	if err != nil {
		return err
	}

	// One statement does the check and the insert. The write pool has one
	// connection and SQLite one writer, so no other request, and no other
	// process (holzcloud user create included), can come between the question
	// "is the table empty" and the row. The users check at the top only spares
	// the hashing: two requests can both pass it, and this is where one of them
	// is turned away. No mutex, no flag in memory, no setup token.
	res, err := h.db.Write.ExecContext(r.Context(),
		`INSERT INTO users (email, password, role)
		 SELECT $1, $2, 'admin' WHERE NOT EXISTS (SELECT 1 FROM users)`,
		email, hash)
	if err != nil {
		return err
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if inserted == 0 {
		// Somebody else was first: the same answer as a setup after the fact,
		// and no session.
		http.NotFound(w, r)
		return nil
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}

	// Auto-login: rotate the session, then go through the same place every
	// other sign-in goes through. Setting the session by hand here is what
	// made the first administrator the one account whose creation and first
	// sign-in were missing from the protocol.
	if lost, err := h.renewSession(w, r); lost || err != nil {
		return err
	}
	h.LogActivity(r, activity.Entry{
		UserID:     &id,
		ActorEmail: email,
		Action:     activity.ActionUserCreate,
		EntityType: "user",
		EntityID:   id,
		Metadata:   map[string]any{"email": email, "rolle": "admin", "einrichtung": true},
	})
	h.completeLogin(r, id, "admin", email)

	http.Redirect(w, r, "/admin/", http.StatusSeeOther)
	return nil
}
