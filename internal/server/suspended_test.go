package server

import (
	"net/http"
	"strings"
	"testing"
)

// suspendedReply is x.com's answer to a suspended account: 403 with code 64.
const suspendedReply = `{"errors":[{"code":64,"message":"Your account is suspended and is not permitted to access this feature."}]}`

// TestSuspendedAccountIsDisabled checks a request x.com refuses with code 64
// turns the account off, as a dead cookie does, so the pool stops sending it
// requests that all fail; the recorded reason names the suspension, so the
// operator does not take it for expired cookies.
func TestSuspendedAccountIsDisabled(t *testing.T) {
	for _, c := range []struct{ method, url string }{
		{http.MethodPost, "/v1/users/50/follow"},
		{http.MethodGet, "/v1/me/follow-requests/incoming"},
	} {
		fake := &statusFake{status: http.StatusForbidden, body: suspendedReply}
		s := statusServer(t, fake)
		w := sendWrite(t, s, c.method, c.url, "")
		accts, err := s.store.ListAccounts()
		if err != nil {
			t.Fatalf("list accounts: %v", err)
		}
		if len(accts) != 1 || accts[0].Enabled || !strings.HasPrefix(accts[0].ErrorMsg, "suspended by x.com") {
			t.Errorf("%s %s: status %d, accounts %+v; want the account disabled with a reason starting \"suspended by x.com\"", c.method, c.url, w.Code, accts)
		}
		if w.Code != http.StatusForbidden {
			t.Errorf("%s %s: status %d; want x.com's 403", c.method, c.url, w.Code)
		}
	}
}

// TestBanReasonKeepsCookieWording checks the other ban codes keep the plain
// reason, so only a real suspension is labeled as one.
func TestBanReasonKeepsCookieWording(t *testing.T) {
	fake := &statusFake{status: http.StatusUnauthorized, body: `{"errors":[{"code":32,"message":"Could not authenticate you."}]}`}
	s := statusServer(t, fake)
	sendWrite(t, s, http.MethodPost, "/v1/users/50/follow", "")
	accts, err := s.store.ListAccounts()
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	if len(accts) != 1 || accts[0].Enabled || accts[0].ErrorMsg != "x.com code 32: Could not authenticate you. (http 401)" {
		t.Errorf("accounts %+v; want disabled with the plain code 32 reason", accts)
	}
}
