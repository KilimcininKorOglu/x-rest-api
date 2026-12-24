package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// comparedCosts records the bcrypt cost of every hash the sign-in form checks a
// password against, and keeps the real comparison.
func comparedCosts(t *testing.T) *[]int {
	t.Helper()
	var costs []int
	compare := comparePassword
	comparePassword = func(hash, password []byte) error {
		cost, err := bcrypt.Cost(hash)
		if err != nil {
			t.Errorf("a password is checked against %q, which costs no work: %v", hash, err)
		}
		costs = append(costs, cost)
		return compare(hash, password)
	}
	t.Cleanup(func() { comparePassword = compare })
	return &costs
}

// TestSignInStartsASession checks the right password opens the panel with a
// session of that admin. The cookie follows the OWASP Session Management Cheat
// Sheet: no script reads it, no other site sends it with a POST, and a browser
// that came over HTTPS never sends it in the clear.
func TestSignInStartsASession(t *testing.T) {
	st := openStore(t)
	h := passwordStore(t, st)
	admin, err := st.GetAdminByUsername("example_admin")
	if err != nil {
		t.Fatalf("GetAdminByUsername: %v", err)
	}
	for _, proto := range []string{"http", "https"} {
		req := postForm("/login", url.Values{"username": {"example_admin"}, "password": {oldPassword}, "csrf": {preToken}})
		req.AddCookie(&http.Cookie{Name: csrfCookie, Value: preToken})
		req.Header.Set("X-Forwarded-Proto", proto)
		rec := httptest.NewRecorder()
		h.Router().ServeHTTP(rec, req)

		wantRedirect(t, rec, "/admin")
		c := sessionCookieOf(t, rec)
		wantSafeCookie(t, c, proto == "https")
		if id, ok := st.SessionAdminID(c.Value); !ok || id != admin.ID {
			t.Errorf("%s: session belongs to admin %d (valid %v), want %d", proto, id, ok, admin.ID)
		}
		if page := get(h, "/accounts", c, nil); page.Code != http.StatusOK {
			t.Errorf("%s: the new session gets %d on a panel page, want 200", proto, page.Code)
		}
	}
}

// wantRedirect checks rec sends the browser to path with a 302.
func wantRedirect(t *testing.T, rec *httptest.ResponseRecorder, path string) {
	t.Helper()
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != path {
		t.Errorf("status %d Location %q, want 302 to %s", rec.Code, rec.Header().Get("Location"), path)
	}
}

// wantSafeCookie checks the attributes that protect a session cookie.
func wantSafeCookie(t *testing.T, c *http.Cookie, secure bool) {
	t.Helper()
	if !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Secure != secure {
		t.Errorf("cookie HttpOnly=%v SameSite=%v Secure=%v; want HttpOnly, Lax and Secure=%v",
			c.HttpOnly, c.SameSite, c.Secure, secure)
	}
}

// sessionCookieOf returns the session cookie a reply sets.
func sessionCookieOf(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			return c
		}
	}
	t.Fatalf("status %d starts no session; body: %s", rec.Code, rec.Body.String())
	return nil
}

// signIn posts the sign-in form.
func signIn(h *Handler, username, password string) *httptest.ResponseRecorder {
	form := url.Values{"username": {username}, "password": {password}, "csrf": {preToken}}
	return post(h, "/login", form, &http.Cookie{Name: csrfCookie, Value: preToken})
}

// wantServerError checks a sign-in that failed on the server is a 500 that does
// not blame the password, starts no session and leaves its cause in the log.
func wantServerError(t *testing.T, rec *httptest.ResponseRecorder, logged, cause string) {
	t.Helper()
	if rec.Code != http.StatusInternalServerError || signsIn(rec) || strings.Contains(rec.Body.String(), "credentials") {
		t.Errorf("status %d body %q; want 500, no session and no word on the credentials", rec.Code, rec.Body)
	}
	if !strings.Contains(logged, cause) {
		t.Errorf("log %q, want the cause %q", logged, cause)
	}
}

// TestSignInOnABrokenDatabase checks a failed lookup is not reported as a wrong
// password and never counts as one, so the operator is not locked out by it.
func TestSignInOnABrokenDatabase(t *testing.T) {
	h := New(closedStore(t), nil, nil, nil)
	for range freeFailures + 2 {
		logged := captureLog(t)
		wantServerError(t, signIn(h, "example_admin", oldPassword), logged.String(), "database is closed")
	}
}

// TestSignInWithAnUnreadableHash checks a stored hash bcrypt cannot read is a
// failure of the server, not a wrong password.
func TestSignInWithAnUnreadableHash(t *testing.T) {
	st, _ := signedInStore(t)
	logged := captureLog(t)
	wantServerError(t, signIn(New(st, nil, nil, nil), "example_admin", oldPassword), logged.String(), "bcrypt")
}

// TestUnknownUsernameCostsTheSameWork checks a sign-in with an unknown username
// does the same bcrypt work as one with a wrong password, and gets the same
// answer (OWASP Authentication Cheat Sheet): the time of the reply would tell
// which usernames exist.
func TestUnknownUsernameCostsTheSameWork(t *testing.T) {
	st := openStore(t)
	hash, err := bcrypt.GenerateFromPassword([]byte(oldPassword), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	addAdmin(t, st, string(hash))
	h := New(st, nil, nil, nil)
	costs := comparedCosts(t)

	var knownFlash string
	for _, username := range []string{"example_admin", "nobody", ""} {
		*costs = nil
		form := url.Values{"username": {username}, "password": {"wrong password"}, "csrf": {preToken}}
		rec := post(h, "/login", form, &http.Cookie{Name: csrfCookie, Value: preToken})
		if !slices.Equal(*costs, []int{bcrypt.DefaultCost}) {
			t.Errorf("username %q: bcrypt costs %v, want one comparison of cost %d", username, *costs, bcrypt.DefaultCost)
		}
		if signsIn(rec) || rec.Code != http.StatusFound || rec.Header().Get("Location") != "/admin/login" {
			t.Errorf("username %q: status %d Location %q, want 302 to /admin/login and no session",
				username, rec.Code, rec.Header().Get("Location"))
		}
		if username == "example_admin" {
			knownFlash = flashOf(t, rec)
		}
		if got := flashOf(t, rec); got != knownFlash {
			t.Errorf("username %q: flash %q, want the one of a wrong password, %q", username, got, knownFlash)
		}
	}
}
