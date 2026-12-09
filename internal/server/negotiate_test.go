package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// serveV1 sends one request with hdr through the v1Routes row at method and
// pattern, with no X-Account, so a read rotates.
func serveV1(t *testing.T, rec *opRecorder, method, pattern, url string, hdr ...string) (*httptest.ResponseRecorder, *Server) {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Method == method && rt.Path == pattern {
			router.Method(rt.Method, rt.Path, rt.Handler)
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, apiReq(method, url, hdr...))
	return w, s
}

// TestPickMedia checks Accept is read as RFC 9110 section 12.5.1 says: the
// most specific matching range sets an offer's q, q 0 refuses it, a q that
// does not parse or lies outside 0 to 1 accepts nothing, media types match
// without regard to case, and a tie goes to the earlier offer (JSON first).
func TestPickMedia(t *testing.T) {
	offers := []string{mediaJSON, mediaRaw, mediaCSV, mediaRSS}
	cases := []struct {
		accept, want string
		ok           bool
	}{
		{"", mediaJSON, true},
		{"*/*", mediaJSON, true},
		{"application/json", mediaJSON, true},
		{"text/csv", mediaCSV, true},
		{"TEXT/CSV", mediaCSV, true},
		{"text/*", mediaCSV, true},
		{"application/rss+xml", mediaRSS, true},
		{"application/vnd.x-rest-api.raw+json", mediaRaw, true},
		{"text/csv;q=0.5, application/vnd.x-rest-api.raw+json", mediaRaw, true},
		{"application/json;q=0.1, text/csv;q=0.9", mediaCSV, true},
		{"application/json;q=0, */*", mediaRaw, true},
		{"*/*, text/csv;q=0", mediaJSON, true},
		{"application/xml", "", false},
		{"text/csv;q=abc", "", false},
		{"text/csv;q=1.5", "", false},
		{"application/json;q=0", "", false},
		{"text/html, image/*", "", false},
	}
	for _, tc := range cases {
		got, ok := pickMedia(tc.accept, offers)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("Accept %q: got %q ok %v; want %q ok %v", tc.accept, got, ok, tc.want, tc.ok)
		}
	}
}

// TestCountRead checks X-Count is taken only as a whole number from 1 to the
// route's maximum, absent means the route's default, and a route without a
// range ignores the header.
func TestCountRead(t *testing.T) {
	r := &countRange{def: 40, max: 200}
	for raw, want := range map[string]int{"": 40, "1": 1, "200": 200, " 5 ": 5} {
		if n, err := r.read(raw); err != nil || n != want {
			t.Errorf("X-Count %q: %d, %v; want %d", raw, n, err, want)
		}
	}
	for _, raw := range []string{"0", "201", "-1", "abc", "1.5", "1000000000", "99999999999999999999", "1e2", "0x10"} {
		if _, err := r.read(raw); err == nil || !strings.Contains(err.Error(), "200") {
			t.Errorf("X-Count %q: error %v; want one naming 200", raw, err)
		}
	}
	var none *countRange
	if n, err := none.read("abc"); err != nil || n != defaultCount {
		t.Errorf("no range: %d, %v; want %d with the header ignored", n, err, defaultCount)
	}
}

// TestRouteRefusesUnofferedMedia checks a route answers 406 before any request
// to x.com when Accept names no media type the route gives: an object has no
// CSV or RSS form, and a tweet list has no XML form.
func TestRouteRefusesUnofferedMedia(t *testing.T) {
	cases := []struct{ pattern, url, accept string }{
		{"/v1/users/{handle}/article-tweets", "/v1/users/12/article-tweets", "application/xml"},
		{"/v1/users/{handle}/article-tweets", "/v1/users/12/article-tweets", "application/json;q=0"},
		{"/v1/topics/{id}", "/v1/topics/12", mediaCSV},
		{"/v1/topics/{id}", "/v1/topics/12", mediaRSS},
		{"/v1/users/{handle}/xchat", "/v1/users/12/xchat", mediaRaw},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t}
		w, s := serveV1(t, rec, http.MethodGet, tc.pattern, tc.url, "Accept", tc.accept)
		if w.Code != http.StatusNotAcceptable || len(rec.ops) != 0 {
			t.Errorf("%s (%s): status %d ops %v; want 406 and no x.com call", tc.url, tc.accept, w.Code, rec.ops)
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, tc.url)
	}
}

// TestRouteRefusesBadCount checks an X-Count outside the route's range is a
// 400 naming the maximum before any request to x.com, in every media type.
func TestRouteRefusesBadCount(t *testing.T) {
	const url = "/v1/users/12/article-tweets"
	for _, count := range []string{"abc", "-1", "0", "201", "1000000000", "1.5"} {
		for _, accept := range []string{mediaJSON, mediaRaw, mediaCSV} {
			rec := &opRecorder{t: t}
			w, s := serveV1(t, rec, http.MethodGet, "/v1/users/{handle}/article-tweets", url, "Accept", accept, "X-Count", count)
			if w.Code != http.StatusBadRequest || len(rec.ops) != 0 || !strings.Contains(w.Body.String(), "200") {
				t.Errorf("X-Count %q (%s): status %d body %s ops %v; want 400 naming 200 and no x.com call", count, accept, w.Code, w.Body.String(), rec.ops)
			}
			assertAccountUntouched(t, s)
			assertNoLocks(t, s, url)
		}
	}
}

// TestCSVReadSendsNextCursor checks a CSV list read answers text/csv and puts
// the next cursor x.com gave in X-Next-Cursor, since a CSV body has no place
// for it.
func TestCSVReadSendsNextCursor(t *testing.T) {
	rec := &opRecorder{t: t, body: communityPostsBody("communities_latest_posts_search_page")}
	w, _ := serveV1(t, rec, http.MethodGet, "/v1/search/community-posts", "/v1/search/community-posts?q=golang",
		"Accept", mediaCSV, "X-Count", "1")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), mediaCSV) {
		t.Fatalf("status %d content-type %q body %s; want 200 text/csv", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	if got := w.Header().Get("X-Next-Cursor"); got != "next-1" {
		t.Errorf("X-Next-Cursor = %q; want next-1", got)
	}
}

// TestProducesFollowsPayload checks the media types each row offers: a write
// answers JSON only, RSS only comes with a tweet list, and JSON is always the
// first offer, so a request with no Accept gets JSON.
func TestProducesFollowsPayload(t *testing.T) {
	for _, rt := range (&Server{}).v1Routes() {
		name := rt.Method + " " + rt.Path
		if len(rt.Produces) == 0 || rt.Produces[0] != mediaJSON {
			t.Errorf("%s: produces %v; want JSON first", name, rt.Produces)
		}
		if rt.write && len(rt.Produces) != 1 {
			t.Errorf("%s: write produces %v; want JSON only", name, rt.Produces)
		}
		if slices.Contains(rt.Produces, mediaRSS) && !slices.Contains(rt.Produces, mediaCSV) {
			t.Errorf("%s: produces %v; RSS without CSV means a non-list payload", name, rt.Produces)
		}
	}
}
