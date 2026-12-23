package admin

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"x-rest-api/internal/store"
)

// The expected behavior comes from the OWASP CSRF Prevention Cheat Sheet: a
// state-changing request whose token is missing, wrong or bound to another
// session is refused before it runs, and logout is not reachable by GET.

const (
	sessionA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	sessionB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	preToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

// addAdmin stores the admin example_admin with two live sessions.
func addAdmin(t *testing.T, st *store.Store, hash string) {
	t.Helper()
	id, err := st.CreateAdmin("example_admin", hash)
	if err != nil {
		t.Fatalf("CreateAdmin: %v", err)
	}
	for _, s := range []string{sessionA, sessionB} {
		if err := st.CreateSession(s, store.AdminUser{ID: id, PasswordHash: hash}, time.Now().Add(time.Hour)); err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
	}
}

// signedInStore holds one admin with two live sessions and one account.
func signedInStore(t *testing.T) (*store.Store, int64) {
	t.Helper()
	st := openStore(t)
	addAdmin(t, st, "not-a-real-hash")
	accID, err := st.CreateAccount("example_user", "at-0001", "ct0-0001", true)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	return st, accID
}

// post sends a form POST through the panel router with the given cookies.
func post(h *Handler, path string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := postForm(path, form)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	rec := httptest.NewRecorder()
	h.Router().ServeHTTP(rec, req)
	return rec
}

// TestCSRFRefusesSignedInPostWithoutMatchingToken checks a signed-in POST is
// refused with 403 unless it carries its own session's token, and that the
// refused request deletes nothing.
func TestCSRFRefusesSignedInPostWithoutMatchingToken(t *testing.T) {
	cases := map[string]url.Values{
		"missing token":         {},
		"empty token":           {"csrf": {""}},
		"wrong token":           {"csrf": {strings.Repeat("0", 64)}},
		"another session token": {"csrf": {sessionCSRF(sessionB)}},
		"raw session id":        {"csrf": {sessionA}},
	}
	for name, form := range cases {
		t.Run(name, func(t *testing.T) {
			st, accID := signedInStore(t)
			h := New(st, nil, nil, nil)
			path := "/accounts/" + strconv.FormatInt(accID, 10) + "/delete"

			rec := post(h, path, form, &http.Cookie{Name: sessionCookie, Value: sessionA})

			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
			}
			if _, err := st.GetAccount(accID); err != nil {
				t.Errorf("account gone after a refused delete: %v", err)
			}
		})
	}
}

// TestCSRFAcceptsOwnSessionToken checks the token the panel renders for a
// session lets that session's POST through.
func TestCSRFAcceptsOwnSessionToken(t *testing.T) {
	st, accID := signedInStore(t)
	h := New(st, nil, nil, nil)
	path := "/accounts/" + strconv.FormatInt(accID, 10) + "/delete"

	rec := post(h, path, url.Values{"csrf": {sessionCSRF(sessionA)}}, &http.Cookie{Name: sessionCookie, Value: sessionA})

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	if _, err := st.GetAccount(accID); err == nil {
		t.Errorf("account still present after an accepted delete")
	}
}

// TestCSRFRefusesSetupWithoutMatchingToken checks the first-run setup form,
// which has no session yet, needs the pre-session cookie and the same value in
// the form. Without it a page on another site could create the admin in the
// operator's browser.
func TestCSRFRefusesSetupWithoutMatchingToken(t *testing.T) {
	form := url.Values{"username": {"intruder"}, "password": {"pw"}, "password2": {"pw"}}
	cases := map[string]struct {
		cookie string
		token  string
	}{
		"no cookie, no token":  {},
		"no cookie, token":     {token: preToken},
		"cookie, no token":     {cookie: preToken},
		"cookie, other token":  {cookie: preToken, token: strings.Repeat("f", 64)},
		"short planted cookie": {cookie: "ab", token: "ab"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			st := openStore(t)
			h := New(st, nil, nil, nil)
			f := maps.Clone(form)
			if c.token != "" {
				f.Set("csrf", c.token)
			}
			var cookies []*http.Cookie
			if c.cookie != "" {
				cookies = append(cookies, &http.Cookie{Name: csrfCookie, Value: c.cookie})
			}

			rec := post(h, "/setup", f, cookies...)

			if rec.Code != http.StatusForbidden {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusForbidden)
			}
			n, err := st.CountAdmins()
			if err != nil {
				t.Fatalf("CountAdmins: %v", err)
			}
			if n != 0 {
				t.Errorf("admins after a refused setup = %d, want 0", n)
			}
		})
	}
}

// TestCSRFAcceptsSetupWithMatchingPreToken checks the double-submit pair the
// setup page hands out lets the first admin be created.
func TestCSRFAcceptsSetupWithMatchingPreToken(t *testing.T) {
	st := openStore(t)
	h := New(st, nil, nil, nil)
	code, _ := openSetup(t, h)

	rec := submitSetup(h, "example_admin", code)

	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusFound)
	}
	n, err := st.CountAdmins()
	if err != nil {
		t.Fatalf("CountAdmins: %v", err)
	}
	if n != 1 {
		t.Errorf("admins after setup = %d, want 1", n)
	}
}

// TestSetupPageHandsOutMatchingToken checks the setup page sets the
// pre-session cookie and renders the same value in the form, so the real form
// passes the guard.
func TestSetupPageHandsOutMatchingToken(t *testing.T) {
	h := New(openStore(t), nil, nil, nil)
	rec := httptest.NewRecorder()
	h.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/setup", nil))

	var tok string
	for _, c := range rec.Result().Cookies() {
		if c.Name == csrfCookie {
			tok = c.Value
			if c.SameSite != http.SameSiteStrictMode || !c.HttpOnly {
				t.Errorf("pre-session cookie SameSite=%v HttpOnly=%v, want Strict and HttpOnly", c.SameSite, c.HttpOnly)
			}
		}
	}
	if !validPreToken(tok) {
		t.Fatalf("setup page set no usable %s cookie (got %q)", csrfCookie, tok)
	}
	if !strings.Contains(rec.Body.String(), `name="csrf" value="`+tok+`"`) {
		t.Errorf("setup form does not carry the cookie's token")
	}
}

// TestLogoutNeedsPostWithToken checks a GET cannot end a session and a POST
// without the session's token is refused; both leave the session valid.
func TestLogoutNeedsPostWithToken(t *testing.T) {
	st, _ := signedInStore(t)
	h := New(st, nil, nil, nil)
	cookie := &http.Cookie{Name: sessionCookie, Value: sessionA}

	get := httptest.NewRequest(http.MethodGet, "/logout", nil)
	get.AddCookie(cookie)
	rec := httptest.NewRecorder()
	h.Router().ServeHTTP(rec, get)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /logout status = %d, want %d", rec.Code, http.StatusMethodNotAllowed)
	}

	if rec := post(h, "/logout", url.Values{}, cookie); rec.Code != http.StatusForbidden {
		t.Errorf("POST /logout without token status = %d, want %d", rec.Code, http.StatusForbidden)
	}
	if _, ok := st.SessionAdminID(sessionA); !ok {
		t.Fatal("session ended by a refused logout")
	}

	if rec := post(h, "/logout", url.Values{"csrf": {sessionCSRF(sessionA)}}, cookie); rec.Code != http.StatusFound {
		t.Errorf("POST /logout with token status = %d, want %d", rec.Code, http.StatusFound)
	}
	if _, ok := st.SessionAdminID(sessionA); ok {
		t.Error("session still valid after logout")
	}
}
