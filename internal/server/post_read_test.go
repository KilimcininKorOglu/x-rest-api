package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// fullRouter is the served root handler of a rawServer, with an enabled API
// key "k-read" that may not write. Writes stay off, the default.
func fullRouter(t *testing.T, rec *opRecorder) (http.Handler, *Server) {
	t.Helper()
	s := rawServer(t, rec)
	if _, err := s.store.CreateAPIKey("reader", "k-read", false, nil); err != nil {
		t.Fatalf("create key: %v", err)
	}
	h, err := s.Routes(http.NotFoundHandler())
	if err != nil {
		t.Fatalf("routes: %v", err)
	}
	return h, s
}

// TestFilteredReadNeedsNoWriteKey checks a POST read is a read: with writes
// off, a key that may not write and no X-Account, the tweet search rotates to
// the one account and answers 200. A write under the same conditions is 403.
func TestFilteredReadNeedsNoWriteKey(t *testing.T) {
	rec := &opRecorder{t: t}
	h, s := fullRouter(t, rec)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, bodyReq(http.MethodPost, "/v1/tweets/search", `{"q":"golang"}`, "Authorization", "Bearer k-read"))
	if w.Code != http.StatusOK || len(rec.ops) != 1 || rec.ops[0] != "SearchTimeline" {
		t.Errorf("search: status %d ops %v body %s; want 200 after one SearchTimeline", w.Code, rec.ops, w.Body.String())
	}
	assertAccountUntouched(t, s)

	write := &opRecorder{t: t}
	h, _ = fullRouter(t, write)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, bodyReq(http.MethodPost, "/v1/tweets/30/like", ``, "Authorization", "Bearer k-read", "X-Account", "alice"))
	if w.Code != http.StatusForbidden || len(write.ops) != 0 {
		t.Errorf("like: status %d ops %v; want 403 and no x.com call", w.Code, write.ops)
	}
}

// TestGetOnUserSearchReadsTheHandle pins what chi does with a GET on a
// POST-only path under /v1/users: it falls through from the static segment to
// the {handle} sibling, so GET /v1/users/search reads the profile of the
// account named search, as it reads any handle. A user named lookup or search
// stays readable.
func TestGetOnUserSearchReadsTheHandle(t *testing.T) {
	rec := &opRecorder{t: t}
	h, s := fullRouter(t, rec)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, apiReq(http.MethodGet, "/v1/users/search", "Authorization", "Bearer k-read"))
	if len(rec.ops) != 1 || rec.ops[0] != "UserByScreenName" || rec.vars[0]["screen_name"] != "search" {
		t.Errorf("status %d ops %v vars %v; want one UserByScreenName for search", w.Code, rec.ops, rec.vars)
	}
	assertAccountUntouched(t, s)
}

// TestGetOnCallAndMePathsIs405 checks a GET on the X Calls and analytics
// searches, which have no {id} sibling for GET, is a 405 with no x.com call.
func TestGetOnCallAndMePathsIs405(t *testing.T) {
	for _, p := range []string{"/v1/calls/search", "/v1/me/analytics", "/v1/me/analytics/overview"} {
		rec := &opRecorder{t: t}
		h, s := fullRouter(t, rec)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, apiReq(http.MethodGet, p, "Authorization", "Bearer k-read"))
		if w.Code != http.StatusMethodNotAllowed || len(rec.ops) != 0 {
			t.Errorf("GET %s: status %d ops %v; want 405 and no x.com call", p, w.Code, rec.ops)
		}
		assertAccountUntouched(t, s)
	}
}
