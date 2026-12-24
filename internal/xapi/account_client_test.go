package xapi

import (
	"errors"
	"io"
	"net/url"
	"strings"
	"sync"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// xURL is the origin every account request goes to.
var xURL = &url.URL{Scheme: "https", Host: "x.com", Path: "/"}

// guestCookie is a cookie x.com sets for an account (measured: guest_id,
// personalization_id and __cf_bm come back on account calls).
func guestCookie() []*fhttp.Cookie {
	return []*fhttp.Cookie{{Name: "guest_id", Value: "v1%3A1", Domain: "x.com", Path: "/"}}
}

func newRealSession(t *testing.T) *Session {
	t.Helper()
	s, err := NewSession("", "", "", "")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	return s
}

func mustAccountClient(t *testing.T, s *Session, a Account) tls_client.HttpClient {
	t.Helper()
	cl, err := s.accountClient(a)
	if err != nil {
		t.Fatalf("accountClient(%d): %v", a.ID, err)
	}
	return cl
}

// TestAccountsKeepSeparateCookies checks a cookie x.com sets for one account
// never reaches another account's client or the credential-free client, and
// stays with the account across requests, as in a browser per account.
func TestAccountsKeepSeparateCookies(t *testing.T) {
	s := newRealSession(t)
	alice := Account{ID: 1, Label: "alice", AuthToken: "a"}
	mustAccountClient(t, s, alice).SetCookies(xURL, guestCookie())
	if got := mustAccountClient(t, s, Account{ID: 2, Label: "bob", AuthToken: "b"}).GetCookies(xURL); len(got) != 0 {
		t.Errorf("bob's client holds %v, want no cookie of alice's", got)
	}
	if got := s.client.GetCookies(xURL); len(got) != 0 {
		t.Errorf("the credential-free client holds %v, want no cookie of alice's", got)
	}
	if got := mustAccountClient(t, s, alice).GetCookies(xURL); len(got) != 1 {
		t.Errorf("alice's next client holds %v, want her guest_id", got)
	}
}

// TestNewCookiesGetNewClient checks an account whose auth_token changed (its
// cookies were replaced) starts with an empty jar, so the old session's cookies
// are not sent with the new one.
func TestNewCookiesGetNewClient(t *testing.T) {
	s := newRealSession(t)
	mustAccountClient(t, s, Account{ID: 1, AuthToken: "old"}).SetCookies(xURL, guestCookie())
	if got := mustAccountClient(t, s, Account{ID: 1, AuthToken: "new"}).GetCookies(xURL); len(got) != 0 {
		t.Errorf("client after new cookies holds %v, want none", got)
	}
}

// TestAccountWithoutIDIsNotKept checks clients for unsaved accounts (a cookie
// check before the insert) are not shared, since id 0 names no one account:
// even a second check of the same cookies starts with an empty jar.
func TestAccountWithoutIDIsNotKept(t *testing.T) {
	s := newRealSession(t)
	mustAccountClient(t, s, Account{AuthToken: "a"}).SetCookies(xURL, guestCookie())
	if got := mustAccountClient(t, s, Account{AuthToken: "a"}).GetCookies(xURL); len(got) != 0 {
		t.Errorf("second unsaved check's client holds %v, want none", got)
	}
	if len(s.accts) != 0 {
		t.Errorf("session keeps %d account clients, want none for unsaved accounts", len(s.accts))
	}
}

// idleFake counts the calls that close its idle connections.
type idleFake struct {
	tls_client.HttpClient
	closed int
}

func (f *idleFake) CloseIdleConnections() { f.closed++ }

// TestForgetAccountDropsItsClient checks nothing of a deleted account's
// transport stays: its client leaves the session and its idle connections close,
// while another account keeps its client.
func TestForgetAccountDropsItsClient(t *testing.T) {
	s := &Session{build: func(string, bool) (tls_client.HttpClient, error) { return &idleFake{}, nil }}
	alice := mustAccountClient(t, s, Account{ID: 1, AuthToken: "a"}).(*idleFake)
	bob := mustAccountClient(t, s, Account{ID: 2, AuthToken: "b"}).(*idleFake)
	s.ForgetAccount(1)
	s.ForgetAccount(3)
	if alice.closed != 1 || bob.closed != 0 {
		t.Errorf("idle connections closed %d times for the deleted account and %d for the other, want 1 and 0", alice.closed, bob.closed)
	}
	if _, kept := s.accts[1]; kept || len(s.accts) != 1 {
		t.Errorf("session keeps %d clients, deleted account's %v; want only the other account's", len(s.accts), kept)
	}
}

// countFake answers every request with a reply that fits its path and counts
// the requests.
type countFake struct {
	tls_client.HttpClient
	mu    sync.Mutex
	calls int
}

func (f *countFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	body := `{}`
	switch {
	case strings.Contains(req.URL.Path, "/graphql/"):
		body = `{"data":{"viewer":{"user_results":{"result":{"__typename":"User","rest_id":"1","core":{"screen_name":"alice"}}}}}}`
	case strings.HasSuffix(req.URL.Path, "verify_credentials.json"):
		body = `{"suspended":false}`
	}
	return &fhttp.Response{StatusCode: 200, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// builtSession is a session whose builder hands out counting fakes, and whose
// credential-free client is shared.
func builtSession(buildErr error) (*Session, *countFake, *[]*countFake) {
	shared := &countFake{}
	var built []*countFake
	s := &Session{client: shared, txID: "pinned", build: func(string, bool) (tls_client.HttpClient, error) {
		if buildErr != nil {
			return nil, buildErr
		}
		f := &countFake{}
		built = append(built, f)
		return f, nil
	}}
	return s, shared, &built
}

// TestAccountCallsUseAccountClient checks GraphQL, REST and media upload calls
// all go through the account's own client and none through the shared one.
func TestAccountCallsUseAccountClient(t *testing.T) {
	s, shared, built := builtSession(nil)
	c := NewClientFor(s, Account{ID: 1, Label: "alice", AuthToken: "a", CT0: "b"})
	if _, err := c.Me(); err != nil {
		t.Fatalf("Me: %v", err)
	}
	if _, err := c.Suspended(); err != nil {
		t.Fatalf("Suspended: %v", err)
	}
	req, err := fhttp.NewRequest(fhttp.MethodPost, "https://upload.x.com/i/media/upload.json", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.doUpload("MediaUpload", req); err != nil {
		t.Fatalf("doUpload: %v", err)
	}
	if shared.calls != 0 || len(*built) != 1 || (*built)[0].calls != 3 {
		t.Errorf("shared client got %d requests, %d account clients built; want 0 and 1 with 3 requests", shared.calls, len(*built))
	}
}

// TestUnbuildableClientFailsWithoutFallback checks an account whose client
// cannot be built fails its calls rather than sending them through the shared
// client, which would leave from another connection.
func TestUnbuildableClientFailsWithoutFallback(t *testing.T) {
	s, shared, _ := builtSession(errors.New("bad proxy"))
	c := NewClientFor(s, Account{ID: 1, Label: "alice", AuthToken: "a", CT0: "b"})
	if _, err := c.Me(); err == nil || !strings.Contains(err.Error(), "bad proxy") {
		t.Errorf("Me err = %v, want the build error", err)
	}
	if shared.calls != 0 {
		t.Errorf("shared client got %d requests, want 0", shared.calls)
	}
}

// TestAccountClientsUnderConcurrency checks concurrent requests of several
// accounts each get one kept client (run with -race).
func TestAccountClientsUnderConcurrency(t *testing.T) {
	s, _, _ := builtSession(nil)
	var mu sync.Mutex
	s.build = func(string, bool) (tls_client.HttpClient, error) {
		mu.Lock()
		defer mu.Unlock()
		return &countFake{}, nil
	}
	got := make([]tls_client.HttpClient, 20)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() {
			cl, err := s.accountClient(Account{ID: int64(i%2 + 1), AuthToken: "t"})
			if err != nil {
				t.Errorf("accountClient: %v", err)
			}
			got[i] = cl
		})
	}
	wg.Wait()
	for i := 2; i < len(got); i++ {
		if got[i] != got[i%2] {
			t.Fatalf("request %d of account %d got another client", i, i%2+1)
		}
	}
}
