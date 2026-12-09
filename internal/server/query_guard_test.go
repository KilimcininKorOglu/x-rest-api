package server

import (
	"net/http"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// TestQueryStringsAreRefused checks route rule 1: a /v1 or /feeds request with
// a query string, a bare "?" included, gets 400 before any key check, x.com
// call or feed read, and a refused feed address logs no token.
func TestQueryStringsAreRefused(t *testing.T) {
	g := newFeedRig(t)
	_, token := g.create("k-alice", userFeed)
	key := []string{"Authorization", "Bearer k-alice"}
	cases := []struct {
		name, method, target, body string
		kv                         []string
	}{
		{"read with a key", http.MethodGet, "/v1/users/12/tweets?count=5", "", key},
		{"bare question mark", http.MethodGet, "/v1/users/12/tweets?", "", key},
		{"no key", http.MethodGet, "/v1/feeds?x=1", "", nil},
		{"POST read", http.MethodPost, "/v1/tweets/search?q=a", `{"q":"a"}`, key},
		{"feed address", http.MethodGet, "/feeds/" + token + "?x=1", "", nil},
	}
	for _, c := range cases {
		w := g.send(c.method, c.target, c.body, c.kv...)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "query strings are not accepted") {
			t.Errorf("%s: status %d body %s, want 400 refusing the query", c.name, w.Code, w.Body.String())
		}
	}
	if len(g.rec.ops) != 0 {
		t.Errorf("x.com got %v after refused requests, want nothing", g.rec.ops)
	}
	assertNoTokenLogged(t, g, token)
	if w := g.send(http.MethodGet, "/feeds/"+token, ""); w.Code != http.StatusOK {
		t.Errorf("feed address without a query: status %d, want 200", w.Code)
	}
	if n := len(g.feedsOf("k-alice")); n != 1 {
		t.Errorf("alice has %d feeds after the refusals, want 1", n)
	}
}

// assertNoTokenLogged fails when a request log row holds the feed token.
func assertNoTokenLogged(t *testing.T, g *feedRig, token string) {
	t.Helper()
	logs, err := g.s.store.ListLogs(store.LogFilter{Limit: 50})
	if err != nil {
		t.Fatalf("list logs: %v", err)
	}
	for _, l := range logs {
		if row := l.Path + " " + l.Query + " " + l.Error; strings.Contains(row, token) {
			t.Errorf("request log row holds the token: %q", row)
		}
	}
}
