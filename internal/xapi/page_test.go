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
		body, err := s.getPage("https://example.com/page", "")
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
	if _, err := s.getPage("https://example.com/page", ""); err == nil || !strings.Contains(err.Error(), "close failed") {
		t.Errorf("err = %v, want the close error", err)
	}
}

// TestGetPageReturnsBody checks the success path returns the whole body.
func TestGetPageReturnsBody(t *testing.T) {
	s, _ := pageSession(respondWith(200, "<html>client</html>", nil))
	body, err := s.getPage("https://example.com/page", "")
	if err != nil || body != "<html>client</html>" {
		t.Errorf("getPage = %q, %v", body, err)
	}
}

// loggedInHome is a minimal home page as x.com serves it to a logged-in browser:
// it references the responsive-web client bundles.
const loggedInHome = `<html><script src="https://abs.twimg.com/responsive-web/client-web/main.abc123.js"></script></html>`

// TestFetchHomeSendsAccountCookie checks the home request carries the account's
// auth_token and ct0, because x.com serves the web client only to a logged-in
// browser.
func TestFetchHomeSendsAccountCookie(t *testing.T) {
	s, seen := pageSession(respondWith(200, loggedInHome, nil))
	s.SetHomeAccount(func() (Account, error) {
		return Account{ID: 3, Label: "acct", AuthToken: "tok123", CT0: "csrf456"}, nil
	})
	body, err := s.fetchHome()
	if err != nil || body != loggedInHome {
		t.Fatalf("fetchHome = %q, %v", body, err)
	}
	req := (*seen)[0]
	if req.URL.String() != "https://x.com/home" {
		t.Errorf("URL = %s, want https://x.com/home", req.URL)
	}
	if got := req.Header["cookie"]; len(got) != 1 || got[0] != "auth_token=tok123; ct0=csrf456" {
		t.Errorf("cookie = %q, want the account's auth_token and ct0", got)
	}
}

// TestFetchHomeWithoutAccountSendsNothing checks that without an account no
// request goes out, since a cookie-less request gets the logged-out page.
func TestFetchHomeWithoutAccountSendsNothing(t *testing.T) {
	cases := map[string]func() (Account, error){
		"no source":    nil,
		"source error": func() (Account, error) { return Account{}, errors.New("no enabled account") },
	}
	for name, source := range cases {
		s, seen := pageSession(respondWith(200, loggedInHome, nil))
		if source != nil {
			s.SetHomeAccount(source)
		}
		if _, err := s.fetchHome(); !errors.Is(err, errNoHomeAccount) {
			t.Errorf("%s: err = %v, want errNoHomeAccount", name, err)
		}
		if len(*seen) != 0 {
			t.Errorf("%s: %d requests sent, want none", name, len(*seen))
		}
	}
}

// TestFetchHomeRejectsLoggedOutPage checks that the logged-out page x.com returns
// for rejected cookies is reported, not parsed as the web client.
func TestFetchHomeRejectsLoggedOutPage(t *testing.T) {
	loggedOut := `<html><script src="https://abs.twimg.com/x-web/x-web/entry-client-logged-out-abc.js"></script></html>`
	s, _ := pageSession(respondWith(200, loggedOut, nil))
	s.SetHomeAccount(func() (Account, error) { return Account{Label: "stale", AuthToken: "a", CT0: "b"}, nil })
	if body, err := s.fetchHome(); err == nil {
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
	if _, err := s.fetchAsset("https://abs.twimg.com/responsive-web/client-web/main.abc.js"); err != nil {
		t.Fatalf("fetchAsset: %v", err)
	}
	// fhttp headers are set under lowercase keys, so read the map directly as well
	// as through the canonical lookup.
	h := (*seen)[0].Header
	if got := append(h["cookie"], h.Values("Cookie")...); len(got) != 0 {
		t.Errorf("asset request cookie = %q, want none", got)
	}
}
