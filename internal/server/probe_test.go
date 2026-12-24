package server

import (
	"database/sql"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"

	"x-rest-api/internal/store"
)

// viewerReply is a Viewer reply that names the synthetic account alice.
const viewerReply = `{"data":{"viewer":{"user_results":{"result":{"__typename":"User","rest_id":"1","core":{"screen_name":"alice","name":"Alice"}}}}}}`

// probeFake answers the Viewer GraphQL read with viewer (viewerReply with 200
// when viewerStatus is 0) and the verify_credentials read with status and
// creds, and counts the verify_credentials reads. Every reply says that 40
// requests are left.
type probeFake struct {
	tls_client.HttpClient
	status       int
	creds        string
	viewerStatus int
	viewer       string
	verifyCalls  int
}

func (f *probeFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	status, body := http.StatusOK, viewerReply
	if f.viewerStatus != 0 {
		status, body = f.viewerStatus, f.viewer
	}
	if strings.HasSuffix(req.URL.Path, "/account/verify_credentials.json") {
		f.verifyCalls++
		status, body = f.status, f.creds
	}
	h := fhttp.Header{}
	h.Set("x-rate-limit-limit", "50")
	h.Set("x-rate-limit-remaining", "40")
	h.Set("x-rate-limit-reset", strconv.FormatInt(time.Now().Add(10*time.Minute).Unix(), 10))
	return &fhttp.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// TestProbeKeepsRateLimitedAccount checks a rate limit during the account test
// (code 88, here with requests left) fails the test but leaves the account on,
// because its cookies are good.
func TestProbeKeepsRateLimitedAccount(t *testing.T) {
	r := probeAccount(t, &probeFake{viewerStatus: http.StatusTooManyRequests,
		viewer: `{"errors":[{"code":88,"message":"Rate limit exceeded."}]}`})
	if r.err == nil || r.disabled {
		t.Errorf("ProbeAccount disabled=%v err=%v; want the upstream error and no disable", r.disabled, r.err)
	}
	if !r.acct.Enabled || r.acct.ErrorMsg != "" {
		t.Errorf("account %+v; want it left enabled with no reason", r.acct)
	}
}

// TestProbeStopsOnViewerAuthFailure checks cookies x.com refuses on the Viewer
// read (401 code 32) disable the account and end the test there, without the
// suspension read.
func TestProbeStopsOnViewerAuthFailure(t *testing.T) {
	f := &probeFake{status: http.StatusOK, creds: `{"suspended":false}`,
		viewerStatus: http.StatusUnauthorized, viewer: `{"errors":[{"code":32,"message":"Could not authenticate you."}]}`}
	r := probeAccount(t, f)
	if r.err == nil || !r.disabled || r.handle != "" {
		t.Errorf("ProbeAccount = %q, %v, %v; want \"\", true and the upstream error", r.handle, r.disabled, r.err)
	}
	if r.acct.Enabled || r.acct.ErrorMsg != "x.com code 32: Could not authenticate you. (http 401)" {
		t.Errorf("account %+v; want disabled with the code 32 reason", r.acct)
	}
	if f.verifyCalls != 0 {
		t.Errorf("verify_credentials read %d times after a failed Viewer read, want 0", f.verifyCalls)
	}
}

// TestVerifyCookiesNamesTheHandle checks the cookies of an account that is about
// to be added give the handle x.com reports for them, and that cookies x.com
// refuses, or a reply without a handle, are an error: the handle becomes the
// account's label.
func TestVerifyCookiesNamesTheHandle(t *testing.T) {
	cases := []struct {
		name   string
		fake   *probeFake
		handle string
	}{
		{"accepted", &probeFake{}, "alice"},
		{"refused", &probeFake{viewerStatus: http.StatusUnauthorized,
			viewer: `{"errors":[{"code":32,"message":"Could not authenticate you."}]}`}, ""},
		{"no handle", &probeFake{viewerStatus: http.StatusOK,
			viewer: strings.Replace(viewerReply, `"screen_name":"alice"`, `"screen_name":""`, 1)}, ""},
	}
	for _, c := range cases {
		got, err := statusServer(t, c.fake).VerifyCookies("at-0002", "ct0-0002", "")
		if got != c.handle || (err != nil) != (c.handle == "") {
			t.Errorf("%s: VerifyCookies = %q, %v; want %q", c.name, got, err, c.handle)
		}
	}
}

// probeResultOf is what one ProbeAccount call answered and left in the store.
type probeResultOf struct {
	handle   string
	disabled bool
	err      error
	acct     store.Account
}

// probeAccount runs ProbeAccount for the only account of a server whose x.com
// is fake, and returns its answer and the account afterwards.
func probeAccount(t *testing.T, fake *probeFake) probeResultOf {
	t.Helper()
	s := statusServer(t, fake)
	var r probeResultOf
	r.handle, r.disabled, r.err = s.ProbeAccount(1)
	accts, err := s.store.ListAccounts()
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	if len(accts) != 1 {
		t.Fatalf("accounts = %d, want 1", len(accts))
	}
	r.acct = accts[0]
	return r
}

// TestProbeMarksADatabaseFailure checks an account the probe cannot read is
// reported as a database failure, so the panel does not show its text as
// x.com's.
func TestProbeMarksADatabaseFailure(t *testing.T) {
	s := statusServer(t, &probeFake{})
	if _, disabled, err := s.ProbeAccount(999); disabled || !errors.Is(err, store.ErrStorage) || !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("ProbeAccount = disabled %v, %v; want a database failure that keeps the missing row", disabled, err)
	}
}

// TestProbeDisablesSuspendedAccount checks the account test reads x.com's
// suspended flag: cookies that sign in but belong to a suspended account turn
// the account off with a reason naming the suspension.
func TestProbeDisablesSuspendedAccount(t *testing.T) {
	r := probeAccount(t, &probeFake{status: http.StatusOK, creds: `{"screen_name":"alice","suspended":true}`})
	if !errors.Is(r.err, errSuspended) || !r.disabled || r.handle != "" {
		t.Errorf("ProbeAccount = %q, %v, %v; want \"\", true, errSuspended", r.handle, r.disabled, r.err)
	}
	if r.acct.Enabled || !strings.HasPrefix(r.acct.ErrorMsg, "suspended by x.com") {
		t.Errorf("account %+v; want disabled with a reason starting \"suspended by x.com\"", r.acct)
	}
}

// TestProbeKeepsActiveAccount checks an account x.com does not mark suspended
// passes the test and stays enabled.
func TestProbeKeepsActiveAccount(t *testing.T) {
	r := probeAccount(t, &probeFake{status: http.StatusOK, creds: `{"screen_name":"alice","suspended":false}`})
	if r.err != nil || r.disabled || r.handle != "alice" {
		t.Errorf("ProbeAccount = %q, %v, %v; want \"alice\", false, nil", r.handle, r.disabled, r.err)
	}
	if !r.acct.Enabled || r.acct.ErrorMsg != "" {
		t.Errorf("account %+v; want enabled with no reason", r.acct)
	}
}

// TestProbeRefusesReplyWithoutHandle checks a reply that names no handle fails
// the account test. The panel stores the handle as the account's label, and
// X-Account finds an account by it, so an empty one must never pass.
func TestProbeRefusesReplyWithoutHandle(t *testing.T) {
	r := probeAccount(t, &probeFake{status: http.StatusOK, creds: `{"suspended":false}`, viewerStatus: http.StatusOK,
		viewer: `{"data":{"viewer":{"user_results":{"result":{"__typename":"User","rest_id":"1","core":{"name":"Alice"}}}}}}`})
	if !errors.Is(r.err, errNoHandle) || r.disabled {
		t.Errorf("ProbeAccount = %q, %v, %v; want errNoHandle and no disable", r.handle, r.disabled, r.err)
	}
	if !r.acct.Enabled || r.acct.ErrorMsg != "" {
		t.Errorf("account %+v; want it left enabled with no reason", r.acct)
	}
}

// TestProbeReachesDisabledAccount checks the account test still asks x.com for
// an account that is turned off, because the operator tests new cookies before
// turning it on. A pass does not turn it on.
func TestProbeReachesDisabledAccount(t *testing.T) {
	s := statusServer(t, &probeFake{status: http.StatusOK, creds: `{"screen_name":"alice","suspended":false}`})
	disable(t, s, "alice")
	handle, disabled, err := s.ProbeAccount(accountID(t, s, "alice"))
	if err != nil || disabled || handle != "alice" {
		t.Errorf("ProbeAccount = %q, %v, %v; want \"alice\", false, nil", handle, disabled, err)
	}
	a, err := s.store.GetAccountByLabel("alice")
	if err != nil {
		t.Fatalf("get account: %v", err)
	}
	if a.Enabled {
		t.Error("the account test turned the account on")
	}
}

// TestProbeSuspensionCodeDisables checks a suspension check x.com refuses with
// code 64 disables the account through the ban rule.
func TestProbeSuspensionCodeDisables(t *testing.T) {
	r := probeAccount(t, &probeFake{status: http.StatusForbidden, creds: suspendedReply})
	if r.err == nil || !r.disabled {
		t.Errorf("ProbeAccount disabled=%v err=%v; want disabled with the upstream error", r.disabled, r.err)
	}
	if r.acct.Enabled || !strings.HasPrefix(r.acct.ErrorMsg, "suspended by x.com") {
		t.Errorf("account %+v; want disabled with a reason starting \"suspended by x.com\"", r.acct)
	}
}

// TestProbeLeavesAccountOnUnreadableCheck checks a suspension check that fails
// for another reason (a reply without the flag, a server error) fails the test
// but leaves the account as it was.
func TestProbeLeavesAccountOnUnreadableCheck(t *testing.T) {
	for _, f := range []*probeFake{
		{status: http.StatusOK, creds: `{"screen_name":"alice"}`},
		{status: http.StatusInternalServerError, creds: `{"errors":[{"code":131,"message":"Internal error"}]}`},
	} {
		r := probeAccount(t, f)
		if r.err == nil || r.disabled {
			t.Errorf("status %d %s: disabled=%v err=%v; want an error and no disable", f.status, f.creds, r.disabled, r.err)
		}
		if !r.acct.Enabled || r.acct.ErrorMsg != "" {
			t.Errorf("status %d %s: account %+v; want it left enabled with no reason", f.status, f.creds, r.acct)
		}
	}
}
