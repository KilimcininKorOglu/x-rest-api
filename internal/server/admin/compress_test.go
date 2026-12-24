package admin

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// TestPanelPagesAreNotCompressed checks only the panel's assets go out with
// gzip. A page holds the CSRF token of its session, and the size of a compressed
// page tells an attacker who can make the browser load it with chosen input what
// the token is (BREACH).
func TestPanelPagesAreNotCompressed(t *testing.T) {
	r := chi.NewRouter()
	r.Mount("/admin", New(openStore(t), nil, nil, nil).Router())
	for path, want := range map[string]string{
		"/admin/setup": "", "/admin/static/styles.css": "gzip", "/admin/static/htmx.min.js": "gzip",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Encoding") != want {
			t.Errorf("%s: status %d encoding %q, want 200 %q", path, rec.Code, rec.Header().Get("Content-Encoding"), want)
		}
	}
}
