package server

import (
	"net/http"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// loggedRows returns the rows of the request log.
func loggedRows(t *testing.T, g *feedRig) []store.RequestLog {
	t.Helper()
	logs, err := g.s.store.ListLogs(store.LogFilter{Limit: 50})
	if err != nil {
		t.Fatalf("list logs: %v", err)
	}
	return logs
}

// TestUnreadableKeysAreNoRefusal checks a valid key is not called invalid when
// the database cannot be read: the caller gets a 503 without the database's
// text, and nothing is sent to x.com.
func TestUnreadableKeysAreNoRefusal(t *testing.T) {
	g := newFeedRig(t)
	if err := g.s.store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	for _, target := range []string{"/v1/users/12/tweets", "/metrics"} {
		w := g.send(http.MethodGet, target, "", "Authorization", "Bearer k-alice")
		if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "sql") {
			t.Errorf("%s: status %d body %s, want 503 without the database error", target, w.Code, w.Body)
		}
	}
	if len(g.rec.ops) != 0 {
		t.Errorf("x.com was asked for %v, want nothing", g.rec.ops)
	}
}

// TestRequestsWithoutAValidKeyFillNoLog checks a caller with no valid key cannot
// grow the database: its requests show in the access log alone.
func TestRequestsWithoutAValidKeyFillNoLog(t *testing.T) {
	g := newFeedRig(t)
	if err := g.s.store.UpdateAPIKey(g.bobKey, "bob-key", false, false, nil); err != nil {
		t.Fatalf("disable key: %v", err)
	}
	cases := []struct {
		name, target string
		status       int
		kv           []string
	}{
		{"no key", "/v1/users/11", http.StatusUnauthorized, nil},
		{"unknown key", "/v1/users/12", http.StatusUnauthorized, []string{"Authorization", "Bearer wrong"}},
		{"disabled key", "/v1/users/13", http.StatusUnauthorized, []string{"Authorization", "Bearer k-bob"}},
		{"query string", "/v1/users/14?x=1", http.StatusBadRequest, nil},
		{"unknown route", "/v1/nothing-here", http.StatusUnauthorized, nil},
		{"unknown feed", "/feeds/" + strings.Repeat("A", 43), http.StatusNotFound, nil},
	}
	for _, c := range cases {
		if w := g.send(http.MethodGet, c.target, "", c.kv...); w.Code != c.status {
			t.Errorf("%s: status %d, want %d", c.name, w.Code, c.status)
		}
		if rows := loggedRows(t, g); len(rows) != 0 {
			t.Fatalf("%s: the request log holds %+v, want nothing", c.name, rows)
		}
	}
	if got := strings.Count(g.access.String(), "\n"); got != len(cases) {
		t.Errorf("access log has %d lines, want %d:\n%s", got, len(cases), g.access.String())
	}
}

// TestRequestsWithAKeyAreLogged checks a request with a valid key gets one row
// that names the key, whether it succeeds or fails.
func TestRequestsWithAKeyAreLogged(t *testing.T) {
	g := newFeedRig(t)
	for i, c := range []struct {
		target string
		status int
	}{
		{"/v1/feeds", http.StatusOK},
		{"/v1/lists/not-a-number", http.StatusBadRequest},
	} {
		if w := g.send(http.MethodGet, c.target, "", "Authorization", "Bearer k-alice"); w.Code != c.status {
			t.Fatalf("GET %s: status %d, want %d: %s", c.target, w.Code, c.status, w.Body.String())
		}
		rows := loggedRows(t, g)
		if len(rows) != i+1 {
			t.Fatalf("GET %s: %d rows, want %d", c.target, len(rows), i+1)
		}
		if l := rows[0]; l.Path != c.target || l.Status != c.status || l.APIKeyID == nil || *l.APIKeyID != g.aliceKey {
			t.Errorf("GET %s: row %+v, want status %d and key %d", c.target, l, c.status, g.aliceKey)
		}
	}
}
