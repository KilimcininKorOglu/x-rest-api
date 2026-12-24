package admin

import (
	"net/http"
	"strings"
	"testing"
)

// TestUnknownPageIsAPanelPage checks a wrong address under /admin keeps the
// operator in the panel: a 404 page with the navigation, stored by no cache.
func TestUnknownPageIsAPanelPage(t *testing.T) {
	h := New(seededStore(t), nil, nil, nil)
	for _, path := range []string{"/nope", "/accounts/1/nope", "/logs/table/nope"} {
		rec := get(h, path, &http.Cookie{Name: sessionCookie, Value: sessionA}, nil)
		if rec.Code != http.StatusNotFound || rec.Header().Get("Content-Type") != htmlContentType {
			t.Errorf("%s: status %d type %q, want a 404 page", path, rec.Code, rec.Header().Get("Content-Type"))
		}
		if body := rec.Body.String(); !strings.Contains(body, "Page not found") || !strings.Contains(body, `href="/admin/accounts"`) {
			t.Errorf("%s: the page lacks its message or the navigation: %s", path, body)
		}
		if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "no-store") {
			t.Errorf("%s: Cache-Control %q, want no-store", path, cc)
		}
	}
}

// TestUnknownPageAsksForSignIn checks a visitor without a session gets the
// sign-in page on a wrong address, as on a right one, so the answers do not tell
// which pages exist.
func TestUnknownPageAsksForSignIn(t *testing.T) {
	h := New(seededStore(t), nil, nil, nil)
	for _, path := range []string{"/nope", "/accounts"} {
		wantRedirect(t, get(h, path, &http.Cookie{Name: sessionCookie, Value: "no-such-session"}, nil), "/admin/login")
	}
}
