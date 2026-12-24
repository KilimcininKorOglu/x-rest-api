package admin

import (
	"errors"
	"net/http"

	"golang.org/x/crypto/bcrypt"

	"x-rest-api/internal/store"
)

// passwordChange stores a new admin password and ends every session. The
// caller's browser goes on with a new session: its old one may be the one that
// was stolen.
func (h *Handler) passwordChange(w http.ResponseWriter, r *http.Request) {
	if h.guesses.refuse(w, r) {
		return
	}
	u, err := h.changePassword(r)
	if err != nil {
		flashFail(w, r, err)
		http.Redirect(w, r, "/admin/settings", http.StatusFound)
		return
	}
	setFlash(w, r, "ok", "password changed, every other session is signed out")
	h.startSession(w, r, u, "/admin/settings")
}

// changePassword checks the current password, then stores the new one. It
// returns the admin with the new hash.
func (h *Handler) changePassword(r *http.Request) (store.AdminUser, error) {
	u, err := h.currentAdmin(r)
	if err != nil {
		return u, err
	}
	err = comparePassword([]byte(u.PasswordHash), []byte(r.FormValue("current_password")))
	if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		return u, refusal("the current password is wrong")
	}
	if err != nil {
		return u, err
	}
	h.guesses.clear(r)
	hash, err := newPasswordHash(r)
	if err != nil {
		return u, err
	}
	if err := h.st.SetAdminPassword(u, hash, entry(r, "password changed", u.Username, "", "")); err != nil {
		return u, adminChanged(err)
	}
	u.PasswordHash = hash
	return u, nil
}

// newPasswordHash reads the new password of a form, typed twice, and hashes it.
func newPasswordHash(r *http.Request) (string, error) {
	pass := r.FormValue("password")
	if pass == "" || pass != r.FormValue("password2") {
		return "", refusal("type the same password in both fields")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(pass), bcrypt.DefaultCost)
	if errors.Is(err, bcrypt.ErrPasswordTooLong) {
		return "", refusal("the password is too long, use at most 72 bytes")
	}
	return string(hash), err
}

// sessionsEnd ends every session and starts a new one for the caller's browser.
func (h *Handler) sessionsEnd(w http.ResponseWriter, r *http.Request) {
	u, err := h.currentAdmin(r)
	if err != nil {
		fail(w, r, err)
		return
	}
	if err := h.st.EndSessions(u.ID, entry(r, "other sessions signed out", u.Username, "", "")); err != nil {
		fail(w, r, err)
		return
	}
	setFlash(w, r, "ok", "every other session is signed out")
	h.startSession(w, r, u, "/admin/settings")
}

// currentAdmin returns the admin the request's session belongs to.
func (h *Handler) currentAdmin(r *http.Request) (store.AdminUser, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return store.AdminUser{}, err
	}
	id, ok := h.st.SessionAdminID(c.Value)
	if !ok {
		return store.AdminUser{}, refusal("the session has ended, sign in again")
	}
	return h.st.GetAdmin(id)
}
