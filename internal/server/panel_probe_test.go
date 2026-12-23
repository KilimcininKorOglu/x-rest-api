package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"x-rest-api/internal/server/admin"
	"x-rest-api/internal/store"
)

// pressPanelTest signs in to the panel of s, presses "Test cookies" for the
// account on its Accounts page, and returns the flash cookie of the reply.
func pressPanelTest(t *testing.T, s *Server, accountPath string) string {
	t.Helper()
	const session = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	adminID, err := s.store.CreateAdmin("example_admin", "not-a-real-hash")
	if err != nil {
		t.Fatalf("CreateAdmin: %v", err)
	}
	u := store.AdminUser{ID: adminID, PasswordHash: "not-a-real-hash"}
	if err := s.store.CreateSession(session, u, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	panel := admin.New(s.store, nil, s.ProbeAccount, nil).Router()
	send := func(req *http.Request) *httptest.ResponseRecorder {
		req.AddCookie(&http.Cookie{Name: "admin_session", Value: session})
		rec := httptest.NewRecorder()
		panel.ServeHTTP(rec, req)
		return rec
	}

	page := send(httptest.NewRequest(http.MethodGet, "/accounts", nil)).Body.String()
	csrf := regexp.MustCompile(`action="/admin` + accountPath + `"><input type="hidden" name="csrf" value="([0-9a-f]+)"`).FindStringSubmatch(page)
	if csrf == nil {
		t.Fatalf("the Accounts page has no form for %s", accountPath)
	}
	req := httptest.NewRequest(http.MethodPost, accountPath, strings.NewReader(url.Values{"csrf": {csrf[1]}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range send(req).Result().Cookies() {
		if c.Name == "flash" {
			return c.Value
		}
	}
	t.Fatal("the account test set no flash")
	return ""
}

// TestPanelTestActsOnTheXReply checks the "Test cookies" button from the form to
// the store: cookies x.com refuses turn the account off, and good ones keep it
// on under the handle x.com names.
func TestPanelTestActsOnTheXReply(t *testing.T) {
	cases := []struct {
		name    string
		fake    *probeFake
		flash   string
		label   string
		enabled bool
	}{
		{"good cookies", &probeFake{status: http.StatusOK, creds: `{"suspended":false}`}, "ok|", "alice", true},
		{"refused cookies", &probeFake{viewerStatus: http.StatusUnauthorized,
			viewer: `{"errors":[{"code":32,"message":"Could not authenticate you."}]}`}, "err|", "old_handle", false},
	}
	for _, c := range cases {
		s := statusServer(t, c.fake)
		if err := s.store.SetAccountLabel(accountID(t, s, "alice"), "old_handle"); err != nil {
			t.Fatalf("SetAccountLabel: %v", err)
		}
		if flash := pressPanelTest(t, s, "/accounts/1/test"); !strings.HasPrefix(flash, c.flash) {
			t.Errorf("%s: flash %q, want type %q", c.name, flash, c.flash)
		}
		a, err := s.store.GetAccount(1)
		if err != nil {
			t.Fatalf("GetAccount: %v", err)
		}
		if a.Label != c.label || a.Enabled != c.enabled {
			t.Errorf("%s: account %q enabled=%v, want %q enabled=%v", c.name, a.Label, a.Enabled, c.label, c.enabled)
		}
	}
}
