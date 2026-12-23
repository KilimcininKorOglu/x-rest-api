package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"x-rest-api/internal/store"
)

// The expected behavior comes from the OWASP Authentication and Session
// Management Cheat Sheets: a password change needs the current password, and it
// ends every session that exists, so a stolen cookie or password stops working.

const oldPassword = "old password"

// passwordStore holds an admin whose password is oldPassword, signed in twice.
func passwordStore(t *testing.T, st *store.Store) *Handler {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(oldPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	addAdmin(t, st, string(hash))
	return New(st, nil, nil, nil)
}

// asA posts a form as the browser that holds session A.
func asA(h *Handler, path string, form url.Values) *httptest.ResponseRecorder {
	form.Set("csrf", sessionCSRF(sessionA))
	return post(h, path, form, &http.Cookie{Name: sessionCookie, Value: sessionA})
}

func changeForm(current, next, repeat string) url.Values {
	return url.Values{"current_password": {current}, "password": {next}, "password2": {repeat}}
}

// canSignIn reports whether the sign-in form accepts the password.
func canSignIn(h *Handler, password string) bool {
	form := url.Values{"username": {"example_admin"}, "password": {password}, "csrf": {preToken}}
	return signsIn(post(h, "/login", form, &http.Cookie{Name: csrfCookie, Value: preToken}))
}

// wantSession checks whether a session id opens the panel.
func wantSession(t *testing.T, st *store.Store, name, id string, want bool) {
	t.Helper()
	if _, ok := st.SessionAdminID(id); ok != want {
		t.Errorf("session %s valid = %v, want %v", name, ok, want)
	}
}

// newSession returns the id of the session a reply starts.
func newSession(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			return c.Value
		}
	}
	t.Fatalf("status %d starts no session; body: %s", rec.Code, rec.Body.String())
	return ""
}

// TestPasswordChangeEndsEveryOldSession checks the old password and both old
// sessions stop working, the caller's own included because it may be the stolen
// one, while the caller's browser goes on with a new session.
func TestPasswordChangeEndsEveryOldSession(t *testing.T) {
	st := openStore(t)
	h := passwordStore(t, st)

	rec := asA(h, "/password", changeForm(oldPassword, "new password", "new password"))

	wantSession(t, st, "of the caller after the change", newSession(t, rec), true)
	wantSession(t, st, "A", sessionA, false)
	wantSession(t, st, "B", sessionB, false)
	if canSignIn(h, oldPassword) {
		t.Error("the old password still signs in")
	}
	if !canSignIn(h, "new password") {
		t.Error("the new password does not sign in")
	}
}

// TestPasswordChangeRefusals checks a refused change tells why and leaves the
// password and both sessions as they were. bcrypt reads at most 72 bytes.
func TestPasswordChangeRefusals(t *testing.T) {
	long := strings.Repeat("a", 73)
	cases := map[string]url.Values{
		"wrong current":   changeForm("guess", "new password", "new password"),
		"missing current": changeForm("", "new password", "new password"),
		"empty new":       changeForm(oldPassword, "", ""),
		"mismatch":        changeForm(oldPassword, "new password", "new passwort"),
		"too long":        changeForm(oldPassword, long, long),
	}
	for name, form := range cases {
		t.Run(name, func(t *testing.T) {
			st := openStore(t)
			h := passwordStore(t, st)

			rec := asA(h, "/password", form)

			if rec.Code != http.StatusFound || !strings.HasPrefix(flashOf(t, rec), "err|") {
				t.Errorf("status %d, flash %q; want a redirect with an error", rec.Code, flashOf(t, rec))
			}
			wantSession(t, st, "A", sessionA, true)
			wantSession(t, st, "B", sessionB, true)
			if !canSignIn(h, oldPassword) {
				t.Error("the old password no longer signs in")
			}
		})
	}
}

// TestSignOutOtherSessions checks the button ends every session that exists,
// keeps the password, and leaves the caller's browser signed in.
func TestSignOutOtherSessions(t *testing.T) {
	st := openStore(t)
	h := passwordStore(t, st)

	rec := asA(h, "/sessions/end", url.Values{})

	wantSession(t, st, "of the caller afterwards", newSession(t, rec), true)
	wantSession(t, st, "A", sessionA, false)
	wantSession(t, st, "B", sessionB, false)
	if !canSignIn(h, oldPassword) {
		t.Error("the password no longer signs in")
	}
}

// TestPasswordRoutesNeedASession checks a caller who is not signed in changes
// nothing, even with the right password and a valid form token.
func TestPasswordRoutesNeedASession(t *testing.T) {
	st := openStore(t)
	h := passwordStore(t, st)
	for _, path := range []string{"/password", "/sessions/end"} {
		form := changeForm(oldPassword, "new password", "new password")
		form.Set("csrf", preToken)

		rec := post(h, path, form, &http.Cookie{Name: csrfCookie, Value: preToken})

		if to := rec.Header().Get("Location"); to != "/admin/login" || signsIn(rec) {
			t.Errorf("%s: status %d to %q; want a redirect to the sign-in page", path, rec.Code, to)
		}
	}
	wantSession(t, st, "A", sessionA, true)
	if !canSignIn(h, oldPassword) {
		t.Error("the password changed")
	}
}

// TestSetupRefusesTooLongPassword checks a first password over bcrypt's 72 bytes
// sends the operator back to the form with the reason, creates no admin and
// leaves the setup code usable.
func TestSetupRefusesTooLongPassword(t *testing.T) {
	st := openStore(t)
	h := New(st, nil, nil, nil)
	code, _ := openSetup(t, h)
	long := strings.Repeat("a", 73)
	form := url.Values{"setup_code": {code}, "username": {"example_admin"}, "password": {long}, "password2": {long}, "csrf": {preToken}}

	rec := post(h, "/setup", form, &http.Cookie{Name: csrfCookie, Value: preToken})

	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/admin/setup" {
		t.Fatalf("status %d, body %q; want a redirect to the form", rec.Code, rec.Body.String())
	}
	if msg := flashOf(t, rec); !strings.Contains(msg, "72 bytes") {
		t.Errorf("flash %q does not name the limit", msg)
	}
	wantAdmins(t, st, 0)
	if !signsIn(submitSetup(h, "example_admin", code)) {
		t.Error("the setup code no longer works")
	}
}

// TestResetAdminReopensSetup checks a reset on the database of a running server
// ends the sessions, and that the server then logs a setup code that creates a
// new admin.
func TestResetAdminReopensSetup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	h := passwordStore(t, st)

	if err := store.ResetAdmin(path); err != nil {
		t.Fatalf("ResetAdmin: %v", err)
	}

	wantAdmins(t, st, 0)
	wantSession(t, st, "A", sessionA, false)
	if canSignIn(h, oldPassword) {
		t.Fatal("the old password still signs in")
	}
	code, _ := openSetup(t, h)
	if !signsIn(submitSetup(h, "example_admin", code)) {
		t.Error("the setup after the reset did not sign the operator in")
	}
}
