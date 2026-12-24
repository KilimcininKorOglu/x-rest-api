package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"x-rest-api/internal/server/admin"
)

// TestPanelPagesAreNotCompressed checks only the panel's assets go out with
// gzip, through the router the server runs. A page holds the CSRF token of its
// session, and the size of a compressed page tells an attacker who can make the
// browser load it with chosen input what the token is (BREACH). A page names its
// type, because compression and browsers must not guess it.
func TestPanelPagesAreNotCompressed(t *testing.T) {
	g := newFeedRig(t)
	h, err := g.s.Routes(admin.New(g.s.store, nil, nil, nil).Router())
	if err != nil {
		t.Fatalf("routes: %v", err)
	}
	for path, want := range map[string]struct{ encoding, contentType string }{
		"/admin/setup":              {"", "text/html; charset=utf-8"},
		"/admin/static/styles.css":  {"gzip", "text/css; charset=utf-8"},
		"/admin/static/htmx.min.js": {"gzip", "text/javascript; charset=utf-8"},
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != want.encoding || w.Header().Get("Content-Type") != want.contentType {
			t.Errorf("%s: status %d encoding %q type %q, want 200 %q %q", path, w.Code,
				w.Header().Get("Content-Encoding"), w.Header().Get("Content-Type"), want.encoding, want.contentType)
		}
	}
}
