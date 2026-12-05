// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package admin

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/holzcloud/holzcloud-cms/internal/activity"
	"github.com/holzcloud/holzcloud-cms/internal/auth"
	usr "github.com/holzcloud/holzcloud-cms/internal/user"
	"github.com/holzcloud/holzcloud-cms/internal/web"
)

// userRow represents a row from the users table.
type userRow struct {
	ID        int64
	Name      string
	Email     string
	Role      string
	Password  string
	CreatedAt string
	// LastLogin is empty for an account that has never been used, which is what
	// makes a forgotten colleague's account visible in the list.
	LastLogin string
	// MayPublish, Limited and SiteCount are the limits, for the list. A
	// SiteCount of zero means every website only when Limited is false; since
	// migration 00052 an editor can be limited to no website, and the list used
	// to print "alle Websites" for both.
	MayPublish bool
	Limited    bool
	SiteCount  int
	// SiteTotal is how many websites there are, so "2 von 5" is readable
	// without counting.
	SiteTotal int
}

// userListData extends LayoutData for the user list page.
type userListData struct {
	web.LayoutData
	Users         []userRow
	SessionUserID int64
	// SSOEnabled says this installation accepts sign-ins from the operator's
	// identity provider. The list says so, because with single sign-on whether
	// an administrator here is protected by two factors is decided there — and
	// that dependency has to be shown rather than left in a source comment.
	SSOEnabled bool
}

// userFormData extends LayoutData for the user create/edit form.
type userFormData struct {
	web.LayoutData
	User   *userRow
	IsEdit bool
	// MayPublish is the tick for the publishing right.
	MayPublish bool
	// Sites are the websites with a tick each, so the form shows the whole
	// answer and what comes back is complete.
	Sites []siteTick
	// RightsComeFromTheDirectory says the ticks below are re-derived from the
	// identity provider's groups on this account's next sign-in.
	//
	// Taking a website away here works, and then the next request of
	// that person's single sign-on session puts it back, because
	// syncRightsFromGroups re-derives the assignment from the groups every time
	// — which is intended and correct. What was missing is that no screen said
	// so, so an operator watched their own change undo itself with nothing to
	// read.
	RightsComeFromTheDirectory bool
	// RightsOnlyAtSignIn says the groups are re-read at a sign-in and not on
	// every request: OpenID Connect without forward authentication.
	RightsOnlyAtSignIn bool
}

// rightsComeFromTheDirectory reports whether this account's website assignment
// is re-derived on every single sign-on request.
//
// Three things have to be true together: single sign-on is on, the operator has
// named the groups that grant a website, and this account is linked to an
// identity. Any one of them false and what is ticked here is what stands.
func (h *Handler) rightsComeFromTheDirectory(r *http.Request, id int64) bool {
	if h.cfg == nil || (!h.cfg.SSOEnabled && !h.cfg.OIDCEnabled) || len(h.cfg.SSOWebsiteGroups) == 0 || h.users == nil {
		return false
	}
	name, err := h.users.LinkedIdentity(r.Context(), id)
	if err != nil {
		// Saying nothing is the safe direction: a wrong warning about where
		// somebody's rights come from is worse than none.
		return false
	}
	return strings.TrimSpace(name) != ""
}

// siteTick is one website in the assignment list.
type siteTick struct {
	ID    int64
	Name  string
	Ticks bool
}

// userPasswordData extends LayoutData for the password change form.
type userPasswordData struct {
	web.LayoutData
	User   *userRow
	IsSelf bool
}

// --- Data access helpers ---

func (h *Handler) listUsers(ctx context.Context) ([]userRow, error) {
	rows, err := h.db.Read.QueryContext(ctx,
		`SELECT id, name, email, role, created_at, COALESCE(last_login_at, '') FROM users ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var users []userRow
	for rows.Next() {
		var u userRow
		if err := rows.Scan(&u.ID, &u.Name, &u.Email, &u.Role, &u.CreatedAt, &u.LastLogin); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

func (h *Handler) getUserByID(ctx context.Context, id int64) (*userRow, error) {
	var u userRow
	err := h.db.Read.QueryRowContext(ctx,
		`SELECT id, name, email, role, password FROM users WHERE id = $1`, id).
		Scan(&u.ID, &u.Name, &u.Email, &u.Role, &u.Password)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// createUser inserts a user and returns the new id, which the caller needs to
// store the rights against.
func (h *Handler) createUser(ctx context.Context, name, email, hash, role string) (int64, error) {
	res, err := h.db.Write.ExecContext(ctx,
		`INSERT INTO users (name, email, password, role) VALUES ($1, $2, $3, $4)`,
		name, email, hash, role)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (h *Handler) updatePassword(ctx context.Context, id int64, hash string) error {
	_, err := h.db.Write.ExecContext(ctx,
		`UPDATE users SET password = $1 WHERE id = $2`, hash, id)
	return err
}

func (h *Handler) deleteUser(ctx context.Context, id int64) error {
	_, err := h.db.Write.ExecContext(ctx,
		`DELETE FROM users WHERE id = $1`, id)
	return err
}

func (h *Handler) countAdmins(ctx context.Context) (int, error) {
	var count int
	err := h.db.Read.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM users WHERE role = 'admin'`).Scan(&count)
	return count, err
}

// --- Handlers ---

// HandleUserList renders the user list page.
func (h *Handler) HandleUserList(w http.ResponseWriter, r *http.Request) error {
	users, err := h.listUsers(r.Context())
	if err != nil {
		return err
	}
	// The limits per person. One query per row, and the list is as long as the
	// editorial team — with twenty people that is twenty very short ones.
	total := 0
	if all, err := h.domains.ListWebsites(r.Context()); err == nil {
		total = len(all)
	}
	for i := range users {
		rights, err := h.users.Rights(r.Context(), users[i].ID)
		if err != nil {
			continue
		}
		users[i].MayPublish = rights.MayPublish
		users[i].Limited = rights.Limited()
		users[i].SiteCount = len(rights.Websites)
		users[i].SiteTotal = total
	}

	data := userListData{
		LayoutData:    web.NewLayoutData(r, h.sm, "Users"),
		Users:         users,
		SessionUserID: h.sm.GetInt64(r.Context(), auth.SessionKeyUserID),
		SSOEnabled:    h.cfg != nil && (h.cfg.SSOEnabled || h.cfg.OIDCEnabled),
	}
	data.ActiveNav = "users"
	return web.RenderAdmin(w, h.templates, r, "user_list", data)
}

// HandleUserCreate handles GET (form) and POST (submit) for creating a user.
func (h *Handler) HandleUserCreate(w http.ResponseWriter, r *http.Request) error {
	if r.Method == http.MethodPost {
		return h.handleUserCreatePost(w, r)
	}

	data := userFormData{
		LayoutData: web.NewLayoutData(r, h.sm, "New user"),
		MayPublish: true,
		Sites:      h.siteTicks(r, usr.Everything()),
	}
	data.ActiveNav = "users"
	return web.RenderAdmin(w, h.templates, r, "user_form", data)
}

func (h *Handler) handleUserCreatePost(w http.ResponseWriter, r *http.Request) error {
	if err := r.ParseForm(); err != nil {
		return err
	}

	name := strings.TrimSpace(r.FormValue("name"))
	email := strings.TrimSpace(r.FormValue("email"))
	password := r.FormValue("password")
	role := r.FormValue("role")

	// Validate
	if email == "" {
		web.SetFlashError(h.sm, r.Context(), "Please give an email address")
		return h.redirectBack(w, r, "/admin/users/new")
	}
	if len(password) < auth.MinPasswordLength {
		web.SetFlashError(h.sm, r.Context(),
			web.Titlef(r, "Password must be at least %d characters", auth.MinPasswordLength))
		return h.redirectBack(w, r, "/admin/users/new")
	}
	if role != "admin" && role != "editor" {
		web.SetFlashError(h.sm, r.Context(), "The role must be administrator or editor")
		return h.redirectBack(w, r, "/admin/users/new")
	}

	hash, err := auth.HashPassword(password, h.argon2Params)
	if err != nil {
		return err
	}

	newID, err := h.createUser(r.Context(), name, email, hash, role)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			web.SetFlashError(h.sm, r.Context(), "A user with that email address already exists")
			return h.redirectBack(w, r, "/admin/users/new")
		}
		return err
	}
	if err := h.users.SetRights(r.Context(), newID, rightsFromForm(r, role)); err != nil {
		return err
	}

	h.LogActivity(r, activity.Entry{
		Action:     activity.ActionUserCreate,
		EntityType: "user",
		EntityID:   newID,
		Metadata:   map[string]any{"email": email, "rolle": role},
	})
	web.SetFlashSuccess(h.sm, r.Context(), "User created")
	return h.redirectBack(w, r, "/admin/users")
}

// HandleUserEdit handles GET (form) and POST (submit) for editing a user.
func (h *Handler) HandleUserEdit(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	if r.Method == http.MethodPost {
		return h.handleUserEditPost(w, r, id)
	}

	user, err := h.getUserByID(r.Context(), id)
	if err != nil {
		return err
	}
	if user == nil {
		http.NotFound(w, r)
		return nil
	}

	rights, err := h.users.Rights(r.Context(), id)
	if err != nil {
		return err
	}
	data := userFormData{
		LayoutData:                 web.NewLayoutData(r, h.sm, "Edit user"),
		User:                       user,
		IsEdit:                     true,
		MayPublish:                 rights.MayPublish,
		Sites:                      h.siteTicks(r, rights),
		RightsComeFromTheDirectory: h.rightsComeFromTheDirectory(r, user.ID),
		// With forward authentication the groups are re-read on every request;
		// through OpenID Connect only at a sign-in, and the hint has to say
		// which of the two it is.
		RightsOnlyAtSignIn: h.cfg != nil && !h.cfg.SSOEnabled && h.cfg.OIDCEnabled,
	}
	data.ActiveNav = "users"
	return web.RenderAdmin(w, h.templates, r, "user_form", data)
}

func (h *Handler) handleUserEditPost(w http.ResponseWriter, r *http.Request, id int64) error {
	if err := r.ParseForm(); err != nil {
		return err
	}

	name := strings.TrimSpace(r.FormValue("name"))
	email := strings.TrimSpace(r.FormValue("email"))
	role := r.FormValue("role")
	redirect := fmt.Sprintf("/admin/users/%d/edit", id)

	if email == "" {
		web.SetFlashError(h.sm, r.Context(), "Please give an email address")
		return h.redirectBack(w, r, redirect)
	}
	if role != "admin" && role != "editor" {
		web.SetFlashError(h.sm, r.Context(), "The role must be administrator or editor")
		return h.redirectBack(w, r, redirect)
	}

	// Safety: cannot demote last admin
	user, err := h.getUserByID(r.Context(), id)
	if err != nil {
		return err
	}
	if user == nil {
		http.NotFound(w, r)
		return nil
	}

	if user.Role == "admin" && role != "admin" {
		count, err := h.countAdmins(r.Context())
		if err != nil {
			return err
		}
		if count <= 1 {
			web.SetFlashError(h.sm, r.Context(), "The last administrator cannot have the role taken away")
			return h.redirectBack(w, r, redirect)
		}
	}

	// Record and rights come from the same form (see rightsFromForm) and are
	// stored by one call, in one transaction. They used to be two steps, the
	// rights first through SetRights, and an address somebody else already has
	// refused the second step with the first one written.
	err = h.users.UpdateWithRights(r.Context(), id, name, email, role, rightsFromForm(r, role))
	if errors.Is(err, usr.ErrDuplicateEmail) {
		web.SetFlashError(h.sm, r.Context(), "A user with that email address already exists")
		return h.redirectBack(w, r, redirect)
	}
	if err != nil {
		return err
	}

	h.LogActivity(r, activity.Entry{
		Action:     activity.ActionUserUpdate,
		EntityType: "user",
		EntityID:   id,
	})
	web.SetFlashSuccess(h.sm, r.Context(), "User saved")
	return h.redirectBack(w, r, "/admin/users")
}

// HandleUserDelete deletes a user (POST only).
func (h *Handler) HandleUserDelete(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	sessionUserID := h.sm.GetInt64(r.Context(), auth.SessionKeyUserID)

	// Safety: cannot delete self
	if id == sessionUserID {
		web.SetFlashError(h.sm, r.Context(), "You cannot delete your own account")
		return h.redirectBack(w, r, "/admin/users")
	}

	// Safety: cannot delete last admin
	user, err := h.getUserByID(r.Context(), id)
	if err != nil {
		return err
	}
	if user == nil {
		http.NotFound(w, r)
		return nil
	}
	if user.Role == "admin" {
		count, err := h.countAdmins(r.Context())
		if err != nil {
			return err
		}
		if count <= 1 {
			web.SetFlashError(h.sm, r.Context(), "The last administrator cannot be deleted")
			return h.redirectBack(w, r, "/admin/users")
		}
	}

	if err := h.deleteUser(r.Context(), id); err != nil {
		return err
	}
	// The account's sessions go with it. A cookie that outlives its account
	// names a user id, and whoever holds that id next would be signed in by it.
	if err := auth.DestroyUserSessions(r.Context(), h.sm, id, ""); err != nil {
		// The account itself is already gone; log and carry on rather than
		// showing a failure for a deletion that did take effect.
		slog.Error("could not end the sessions of a deleted user", "err", err, "user_id", id)
	}

	h.LogActivity(r, activity.Entry{
		Action:     activity.ActionUserDelete,
		EntityType: "user",
		EntityID:   id,
	})
	web.SetFlashSuccess(h.sm, r.Context(), "User deleted")
	return h.redirectBack(w, r, "/admin/users")
}

// HandlePasswordChange handles GET (form) and POST (submit) for changing a user's password.
func (h *Handler) HandlePasswordChange(w http.ResponseWriter, r *http.Request) error {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return nil
	}

	user, err := h.getUserByID(r.Context(), id)
	if err != nil {
		return err
	}
	if user == nil {
		http.NotFound(w, r)
		return nil
	}

	sessionUserID := h.sm.GetInt64(r.Context(), auth.SessionKeyUserID)
	isSelf := id == sessionUserID

	// Non-admin users can only change their own password
	sessionRole := h.sm.GetString(r.Context(), auth.SessionKeyUserRole)
	if !isSelf && sessionRole != "admin" {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return nil
	}

	if r.Method == http.MethodPost {
		// Setting somebody else's password takes their account over, so it
		// asks for the password again. One's own needs no second question:
		// the form already asks for the current one.
		if !isSelf && !auth.EnsureFreshPassword(h.sm, w, r) {
			return nil
		}
		return h.handlePasswordChangePost(w, r, user, isSelf)
	}

	data := userPasswordData{
		LayoutData: web.NewLayoutData(r, h.sm, "Change password"),
		User:       user,
		IsSelf:     isSelf,
	}
	data.ActiveNav = "users"
	return web.RenderAdmin(w, h.templates, r, "user_password", data)
}

func (h *Handler) handlePasswordChangePost(w http.ResponseWriter, r *http.Request, user *userRow, isSelf bool) error {
	if err := r.ParseForm(); err != nil {
		return err
	}

	redirect := fmt.Sprintf("/admin/users/%d/password", user.ID)

	// Self-change requires current password. It is the same kind of check as the
	// confirmation step (a signed-in session proving the password), so it shares
	// that throttle: left open it would be a free guessing place for a stolen
	// session, one screen over.
	if isSelf {
		client, _ := h.clientIP.ThrottleKey(r)
		attempt, wait := h.loginThrottle.Confirm().Reserve(client, strconv.FormatInt(user.ID, 10))
		if attempt == nil {
			slog.Warn("password change rate limited", "user_id", user.ID, "retry_after_s", int(wait.Seconds()))
			web.SetFlashError(h.sm, r.Context(),
				web.Titlef(r, "Too many failed attempts. Try again in %d minutes.", int(wait.Minutes())+1))
			return h.redirectBack(w, r, redirect)
		}
		// Given back unless settled below: a busy gate or an error is not a guess.
		defer attempt.Refund()

		ok, err := auth.VerifyOwnPassword(r.FormValue("current_password"), user.Password)
		if errors.Is(err, auth.ErrBusy) {
			web.SetFlashError(h.sm, r.Context(), "The server is busy checking other passwords. Please try again in a moment.")
			return h.redirectBack(w, r, redirect)
		}
		if err != nil {
			return err
		}
		if !ok {
			attempt.Fail()
			web.SetFlashError(h.sm, r.Context(), "The current password is not right")
			return h.redirectBack(w, r, redirect)
		}
		attempt.Succeed()
	}

	newPassword := r.FormValue("new_password")
	confirmPassword := r.FormValue("confirm_password")

	if len(newPassword) < auth.MinPasswordLength {
		web.SetFlashError(h.sm, r.Context(),
			web.Titlef(r, "New password must be at least %d characters", auth.MinPasswordLength))
		return h.redirectBack(w, r, redirect)
	}
	if newPassword != confirmPassword {
		web.SetFlashError(h.sm, r.Context(), "The passwords do not match")
		return h.redirectBack(w, r, redirect)
	}

	hash, err := auth.HashPassword(newPassword, h.argon2Params)
	if err != nil {
		return err
	}

	if err := h.updatePassword(r.Context(), user.ID, hash); err != nil {
		return err
	}

	// End the user's other sessions: a password change is how someone locks out
	// an attacker who already holds a session cookie. The current session is
	// kept when a user changes their own password, so they stay signed in.
	var keep string
	if isSelf {
		keep = h.sm.Token(r.Context())
	}
	if err := auth.DestroyUserSessions(r.Context(), h.sm, user.ID, keep); err != nil {
		// The password itself is already changed; log and carry on rather than
		// showing a failure for a change that did take effect.
		slog.Error("could not end other sessions after password change", "err", err, "user_id", user.ID)
	}

	web.SetFlashSuccess(h.sm, r.Context(), "Password changed")
	// One's own password leads back to one's own account page. The user list
	// is an administrator's screen, and an editor sent there read "Forbidden".
	if isSelf {
		return h.redirectBack(w, r, "/admin/konto")
	}
	return h.redirectBack(w, r, "/admin/users")
}

// redirectBack sends an HX-Redirect for htmx or a 303 redirect for standard requests.
func (h *Handler) redirectBack(w http.ResponseWriter, r *http.Request, url string) error {
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Redirect", url)
		return nil
	}
	http.Redirect(w, r, url, http.StatusSeeOther)
	return nil
}
