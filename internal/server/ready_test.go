package server

import (
	"net/http"
	"strings"
	"testing"
)

// TestReadyFollowsTheDatabase checks /ready needs no key, is never cached, and
// turns into a 503 when the database fails, while /health still reports the
// running process. The caller learns no database text; the log holds it.
func TestReadyFollowsTheDatabase(t *testing.T) {
	g := newMetricsRig(t, &latestFake{})
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		w := g.send(method, "/ready", "")
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: status %d, Cache-Control %q, want 200 and no-store", method, w.Code, w.Header().Get("Cache-Control"))
		}
	}
	if err := g.s.store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	out := captureLog(t)
	w := g.send(http.MethodGet, "/ready", "")
	body := w.Body.String()
	if w.Code != http.StatusServiceUnavailable || !strings.Contains(body, `"code":"unavailable"`) || strings.Contains(body, "sql") {
		t.Errorf("status %d, body %s, want a 503 without the database's text", w.Code, body)
	}
	wantFields(t, lineWith(t, out.String(), "not ready"), "database is closed", "request_id="+w.Header().Get("X-Request-Id"))
	if w := g.send(http.MethodGet, "/health", ""); w.Code != http.StatusOK {
		t.Errorf("/health: status %d, want 200", w.Code)
	}
}
