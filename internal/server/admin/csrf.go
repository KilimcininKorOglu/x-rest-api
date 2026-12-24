package admin

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
)

// Every panel POST carries a CSRF token in the "csrf" form field (the
// synchronizer-token pattern). A signed-in browser's token is derived from its
// session id, so it is valid for that session only. Before sign-in (setup and
// login) there is no session, so the token is a random value held in a
// SameSite=Strict cookie and echoed by the form (double submit).
const (
	csrfField  = "csrf"
	csrfCookie = "admin_csrf"
)

// maxFormBytes bounds the body of a panel request. The longest form holds an
// account's cookies and a proxy address.
const maxFormBytes = 64 << 10

// sessionCSRF derives the CSRF token for one session. The session id is a
// secret 256-bit value in an HttpOnly cookie, so a page on another site can
// neither read it nor compute the token.
func sessionCSRF(sessionID string) string {
	sum := sha256.Sum256([]byte("x-rest-api admin csrf\x00" + sessionID))
	return hex.EncodeToString(sum[:])
}

// expectedCSRF returns the token a request must carry: the session's token when
// it carries a valid session, else the pre-session cookie, else "" (no token
// can match).
func (h *Handler) expectedCSRF(r *http.Request) string {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if _, ok := h.st.SessionAdminID(c.Value); ok {
			return sessionCSRF(c.Value)
		}
	}
	if c, err := r.Cookie(csrfCookie); err == nil && validPreToken(c.Value) {
		return c.Value
	}
	return ""
}

// validPreToken accepts only the shape newToken produces, so a planted short or
// empty cookie never becomes the expected token.
func validPreToken(v string) bool {
	if len(v) != 64 {
		return false
	}
	_, err := hex.DecodeString(v)
	return err == nil
}

// csrfToken returns the token for the page being rendered. Without a session
// it reuses the pre-session cookie or sets a new one, so two open sign-in tabs
// share one token.
func (h *Handler) csrfToken(w http.ResponseWriter, r *http.Request) string {
	if tok := h.expectedCSRF(r); tok != "" {
		return tok
	}
	tok := newToken()
	// #nosec G124 -- Secure is set at runtime via secureCookie(r); HttpOnly and SameSite are always on.
	http.SetCookie(w, &http.Cookie{
		Name: csrfCookie, Value: tok, Path: "/admin",
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: secureCookie(r),
	})
	return tok
}

// csrfGuard refuses every POST whose token is missing or does not match, before
// the handler runs, so a refused request changes nothing.
func (h *Handler) csrfGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
		if r.Method == http.MethodPost && !h.csrfOK(r) {
			http.Error(w, "missing or invalid CSRF token; reload the page and try again", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// csrfOK reads the token with ParseForm, which leaves a multipart body unread:
// the guard runs before the sign-in check, and no panel form uploads a file. A
// form it cannot read whole has no token.
func (h *Handler) csrfOK(r *http.Request) bool {
	if err := r.ParseForm(); err != nil {
		return false
	}
	want := h.expectedCSRF(r)
	got := r.PostForm.Get(csrfField)
	return want != "" && subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1
}
