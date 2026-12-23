package admin

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

var loggedCode = regexp.MustCompile(`setup code ([A-Z2-7]{26})`)

// openSetup opens the setup page and returns the code the server wrote to its
// log for it, with the page it answered.
func openSetup(t *testing.T, h *Handler) (code, page string) {
	t.Helper()
	var logged bytes.Buffer
	before := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(before)
	rec := httptest.NewRecorder()
	h.Router().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/setup", nil))
	m := loggedCode.FindStringSubmatch(logged.String())
	if m == nil {
		t.Fatalf("the log holds no setup code: %q", logged.String())
	}
	return m[1], rec.Body.String()
}

// submitSetup posts a setup form that is complete but for the given code.
func submitSetup(h *Handler, username string, code ...string) *httptest.ResponseRecorder {
	form := url.Values{"username": {username}, "password": {"pw"}, "password2": {"pw"}, "csrf": {preToken}}
	if code != nil {
		form["setup_code"] = code
	}
	return post(h, "/setup", form, &http.Cookie{Name: csrfCookie, Value: preToken})
}

// signsIn reports whether a reply starts a panel session.
func signsIn(rec *httptest.ResponseRecorder) bool {
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			return true
		}
	}
	return false
}

func wantAdmins(t *testing.T, st *store.Store, want int) {
	t.Helper()
	n, err := st.CountAdmins()
	if err != nil {
		t.Fatalf("CountAdmins: %v", err)
	}
	if n != want {
		t.Errorf("admins = %d, want %d", n, want)
	}
}

// TestSetupRefusesACallerWithoutTheCode checks whoever reaches a new server
// first cannot claim it: without the code from the server's log a setup
// creates no admin and starts no session. The first round posts before any
// setup page was opened, when no code exists that an empty field could match.
func TestSetupRefusesACallerWithoutTheCode(t *testing.T) {
	cases := map[string][]string{
		"missing": nil,
		"empty":   {""},
		"blank":   {"  "},
		"wrong":   {strings.Repeat("A", 26)},
	}
	for name, code := range cases {
		t.Run(name, func(t *testing.T) {
			st := openStore(t)
			h := New(st, nil, nil, nil)
			if signsIn(submitSetup(h, "intruder", code...)) {
				t.Error("signed in before a code exists")
			}
			wantAdmins(t, st, 0)

			openSetup(t, h)
			if signsIn(submitSetup(h, "intruder", code...)) {
				t.Error("signed in without the code")
			}
			wantAdmins(t, st, 0)
		})
	}
}

// TestSetupTakesTheLoggedCodeOnce checks the code from the log creates the
// first admin, that the page anyone can open does not show it, that a typo in
// the password does not use it up, and that it is worthless afterwards.
func TestSetupTakesTheLoggedCodeOnce(t *testing.T) {
	st := openStore(t)
	h := New(st, nil, nil, nil)
	code, page := openSetup(t, h)
	if strings.Contains(page, code) {
		t.Error("the setup page shows the code")
	}
	submitSetup(h, "", code)
	wantAdmins(t, st, 0)

	if !signsIn(submitSetup(h, "example_admin", " "+code+"\n")) {
		t.Error("the code from the log did not sign the operator in")
	}
	wantAdmins(t, st, 1)
	if h.setup.matches(code) {
		t.Error("the code still works after the setup")
	}
}
