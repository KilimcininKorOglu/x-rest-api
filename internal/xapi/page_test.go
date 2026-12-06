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
