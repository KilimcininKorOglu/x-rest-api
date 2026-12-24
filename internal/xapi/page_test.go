package xapi

import (
	"errors"
	"io"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// stubBody is a response body whose Close result the test controls.
type stubBody struct {
	io.Reader
	closeErr error
}

func (b stubBody) Close() error { return b.closeErr }

// pageSession returns a Session whose page GETs are answered by respond, and the
// requests it saw.
func pageSession(respond func(*http.Request) (*http.Response, error)) (*Session, *[]*http.Request) {
	var seen []*http.Request
	s := &Session{userAgent: "test-agent", do: func(r *http.Request) (*http.Response, error) {
		seen = append(seen, r)
		return respond(r)
	}}
	return s, &seen
}

func respondWith(status int, body string, closeErr error) func(*http.Request) (*http.Response, error) {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: stubBody{strings.NewReader(body), closeErr}}, nil
	}
}

// TestGetPageRejectsNon2xx checks that a block or error page is reported, not
// returned as page text for the parsers to scan.
func TestGetPageRejectsNon2xx(t *testing.T) {
	for _, status := range []int{301, 403, 404, 429, 503} {
		s, _ := pageSession(respondWith(status, "<html>blocked</html>", nil))
		body, err := s.getPage(t.Context(), "https://example.com/page", "")
		if err == nil {
			t.Errorf("status %d: got body %q and no error", status, body)
			continue
		}
		if !strings.Contains(err.Error(), "http ") {
			t.Errorf("status %d: error %q does not name the HTTP status", status, err)
		}
	}
}

// TestGetPageReportsCloseError checks that a failed body close is not discarded.
func TestGetPageReportsCloseError(t *testing.T) {
	s, _ := pageSession(respondWith(200, "ok", errors.New("close failed")))
	if _, err := s.getPage(t.Context(), "https://example.com/page", ""); err == nil || !strings.Contains(err.Error(), "close failed") {
		t.Errorf("err = %v, want the close error", err)
	}
}

// TestGetPageReturnsBody checks the success path returns the whole body.
func TestGetPageReturnsBody(t *testing.T) {
	s, _ := pageSession(respondWith(200, "<html>client</html>", nil))
	body, err := s.getPage(t.Context(), "https://example.com/page", "")
	if err != nil || body != "<html>client</html>" {
		t.Errorf("getPage = %q, %v", body, err)
	}
}

// loggedInHome is a minimal home page as x.com serves it to a logged-in browser:
// it references the responsive-web client bundles.
const loggedInHome = `<html><script src="https://abs.twimg.com/responsive-web/client-web/main.abc123.js"></script></html>`

// loggedOutPage is the page x.com serves a request it does not give the web
// client: it references only the logged-out client.
const loggedOutPage = `<html><script src="https://abs.twimg.com/x-web/x-web/entry-client-logged-out-abc.js"></script></html>`

// respondByURL answers each page GET with the status and body listed for its
// URL, and 404 for any other URL.
func respondByURL(pages map[string]struct {
	status int
	body   string
}) func(*http.Request) (*http.Response, error) {
	return func(r *http.Request) (*http.Response, error) {
		p, ok := pages[r.URL.String()]
		if !ok {
			p.status = 404
		}
		return &http.Response{StatusCode: p.status, Body: stubBody{strings.NewReader(p.body), nil}}, nil
	}
}

// requestCookie returns the Cookie header values of r under both the lowercase
// key fhttp sets and the canonical key.
func requestCookie(r *http.Request) []string {
	return append(r.Header["cookie"], r.Header.Values("Cookie")...)
}

// TestFetchHomeReadsJFWithoutCookie checks the web client page comes from
// x.com/i/jf/ with no cookie, and that x.com/home is not loaded when jf serves
// the web client, so no account cookie leaves for a page load.
func TestFetchHomeReadsJFWithoutCookie(t *testing.T) {
	s, seen := pageSession(respondWith(200, loggedInHome, nil))
	s.SetHomeAccount(func() (Account, error) {
		return Account{ID: 3, Label: "acct", AuthToken: "tok123", CT0: "csrf456"}, nil
	})
	body, err := s.fetchHome(t.Context())
	if err != nil || body != loggedInHome {
		t.Fatalf("fetchHome = %q, %v", body, err)
	}
	if len(*seen) != 1 {
		t.Fatalf("requests = %d, want one GET of https://x.com/i/jf/", len(*seen))
	}
	if u := (*seen)[0].URL.String(); u != "https://x.com/i/jf/" {
		t.Errorf("URL = %s, want https://x.com/i/jf/", u)
	}
	if got := requestCookie((*seen)[0]); len(got) != 0 {
		t.Errorf("jf request cookie = %q, want none", got)
	}
}

// TestFetchHomeFallsBackToAccountHome checks that when x.com/i/jf/ fails or
// lacks the web client, x.com/home is loaded with the account's cookies.
func TestFetchHomeFallsBackToAccountHome(t *testing.T) {
	for name, jf := range map[string]struct {
		status int
		body   string
	}{"error status": {503, "busy"}, "logged-out page": {200, loggedOutPage}} {
		s, seen := pageSession(respondByURL(map[string]struct {
			status int
			body   string
		}{"https://x.com/i/jf/": jf, "https://x.com/home": {200, loggedInHome}}))
		s.SetHomeAccount(func() (Account, error) {
			return Account{ID: 3, Label: "acct", AuthToken: "tok123", CT0: "csrf456"}, nil
		})
		body, err := s.fetchHome(t.Context())
		if err != nil || body != loggedInHome {
			t.Errorf("%s: fetchHome = %q, %v; want the account home page", name, body, err)
			continue
		}
		if len(*seen) != 2 || (*seen)[1].URL.String() != "https://x.com/home" {
			t.Errorf("%s: %d requests; want jf then https://x.com/home", name, len(*seen))
			continue
		}
		if got := requestCookie((*seen)[0]); len(got) != 0 {
			t.Errorf("%s: jf request cookie = %q, want none", name, got)
		}
		if got := (*seen)[1].Header["cookie"]; len(got) != 1 || got[0] != "auth_token=tok123; ct0=csrf456" {
			t.Errorf("%s: home request cookie = %q, want the account's auth_token and ct0", name, got)
		}
	}
}

// TestFetchHomeJFFailureStartsRetryWait checks that a failed jf load with no
// account for x.com/home is not reported as "nothing sent": the key build waits
// txRetryAfter before it loads jf again, instead of loading it on every request.
func TestFetchHomeJFFailureStartsRetryWait(t *testing.T) {
	s, seen := pageSession(respondWith(503, "busy", nil))
	g := s.newTxGen()
	for i := range 2 {
		_, _, err := g.TransactionID("GET", "/p")
		if err == nil || errors.Is(err, errNoHomeAccount) {
			t.Fatalf("call %d: err = %v; want a load error that is not errNoHomeAccount", i, err)
		}
	}
	if len(*seen) != 1 {
		t.Errorf("page requests = %d, want 1: the second call must wait", len(*seen))
	}
}

// TestFetchAccountHomeSendsAccountCookie checks the home request carries the
// account's auth_token and ct0, because x.com serves the web client on
// x.com/home only to a logged-in browser.
func TestFetchAccountHomeSendsAccountCookie(t *testing.T) {
	s, seen := pageSession(respondWith(200, loggedInHome, nil))
	s.SetHomeAccount(func() (Account, error) {
		return Account{ID: 3, Label: "acct", AuthToken: "tok123", CT0: "csrf456"}, nil
	})
	body, err := s.fetchAccountHome(t.Context())
	if err != nil || body != loggedInHome {
		t.Fatalf("fetchAccountHome = %q, %v", body, err)
	}
	req := (*seen)[0]
	if req.URL.String() != "https://x.com/home" {
		t.Errorf("URL = %s, want https://x.com/home", req.URL)
	}
	if got := req.Header["cookie"]; len(got) != 1 || got[0] != "auth_token=tok123; ct0=csrf456" {
		t.Errorf("cookie = %q, want the account's auth_token and ct0", got)
	}
}

// TestFetchAccountHomeWithoutAccountSendsNothing checks that without an account
// no x.com/home request goes out, since a cookie-less request gets the
// logged-out page there.
func TestFetchAccountHomeWithoutAccountSendsNothing(t *testing.T) {
	cases := map[string]func() (Account, error){
		"no source":    nil,
		"source error": func() (Account, error) { return Account{}, errors.New("no enabled account") },
	}
	for name, source := range cases {
		s, seen := pageSession(respondWith(200, loggedInHome, nil))
		if source != nil {
			s.SetHomeAccount(source)
		}
		if _, err := s.fetchAccountHome(t.Context()); !errors.Is(err, errNoHomeAccount) {
			t.Errorf("%s: err = %v, want errNoHomeAccount", name, err)
		}
		if len(*seen) != 0 {
			t.Errorf("%s: %d requests sent, want none", name, len(*seen))
		}
	}
}

// TestFetchHomeRejectsLoggedOutPage checks that the logged-out page x.com returns
// on jf and for rejected cookies on x.com/home is reported, not parsed as the
// web client.
func TestFetchHomeRejectsLoggedOutPage(t *testing.T) {
	s, _ := pageSession(respondWith(200, loggedOutPage, nil))
	s.SetHomeAccount(func() (Account, error) { return Account{Label: "stale", AuthToken: "a", CT0: "b"}, nil })
	if body, err := s.fetchHome(t.Context()); err == nil {
		t.Errorf("logged-out page returned as %q with no error", body)
	}
}

// TestPageClientHasNoCookieJar checks page GETs do not share a cookie jar: the
// home page is loaded with one account's cookies, and a shared jar would keep the
// cookies x.com sets in reply and attach them to other requests.
func TestPageClientHasNoCookieJar(t *testing.T) {
	s, err := NewSession("", "", "", "")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if jar := s.pages.GetCookieJar(); jar != nil {
		t.Errorf("page client has a cookie jar (%T), want none", jar)
	}
}

// TestFetchAssetSendsNoCookie checks that a client asset request carries no
// Cookie header, so no account credential leaves x.com.
func TestFetchAssetSendsNoCookie(t *testing.T) {
	s, seen := pageSession(respondWith(200, "js", nil))
	if _, err := s.fetchAsset(t.Context(), "https://abs.twimg.com/responsive-web/client-web/main.abc.js"); err != nil {
		t.Fatalf("fetchAsset: %v", err)
	}
	// fhttp headers are set under lowercase keys, so read the map directly as well
	// as through the canonical lookup.
	h := (*seen)[0].Header
	if got := append(h["cookie"], h.Values("Cookie")...); len(got) != 0 {
		t.Errorf("asset request cookie = %q, want none", got)
	}
}
