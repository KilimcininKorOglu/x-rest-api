package server

import (
	"net/http"
	"testing"
)

// TestFeedRefusalsAreNotCached checks no browser or proxy keeps a refusal of a
// feed address: RFC 9111 lets a cache keep a 404 that says nothing, so a feed
// would stay gone after its key is enabled again. A served feed keeps its five
// minutes.
func TestFeedRefusalsAreNotCached(t *testing.T) {
	g := newFeedRig(t)
	_, token := g.create("k-alice", userFeed)
	check := func(name, target string, status int, cache string) {
		t.Helper()
		w := g.send(http.MethodGet, target, "")
		if w.Code != status || w.Header().Get("Cache-Control") != cache {
			t.Errorf("%s: status %d Cache-Control %q, want %d %q", name, w.Code, w.Header().Get("Cache-Control"), status, cache)
		}
	}
	check("served", "/feeds/"+token, http.StatusOK, "max-age=300")
	check("query string", "/feeds/"+token+"?a=1", http.StatusBadRequest, "no-store")
	check("unknown token", "/feeds/unknown", http.StatusNotFound, "no-store")
	if err := g.s.store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	check("database error", "/feeds/"+token, http.StatusInternalServerError, "no-store")
}
