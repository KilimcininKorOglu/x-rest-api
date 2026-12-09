package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/go-chi/chi/v5"
)

// postsOnlyBody is a UserOriginalsTimeline reply reduced to its shape: one
// tweet, then a bottom cursor.
const postsOnlyBody = `{"data":{"user":{"result":{"timeline":{"timeline":{"instructions":[` +
	`{"type":"TimelineAddEntries","entries":[` +
	`{"entryId":"tweet-31","content":{"entryType":"TimelineTimelineItem","itemContent":{"itemType":"TimelineTweet",` +
	`"tweet_results":{"result":{"__typename":"Tweet","rest_id":"31",` +
	`"core":{"user_results":{"result":{"__typename":"User","rest_id":"12","core":{"screen_name":"alice","name":"Alice"},"legacy":{}}}},` +
	`"legacy":{"full_text":"Example post","id_str":"31","user_id_str":"12","conversation_id_str":"31"}}}}}},` +
	`{"entryId":"cursor-bottom-1","content":{"entryType":"TimelineTimelineCursor","cursorType":"Bottom","value":"next-1"}}` +
	`]}]}}}}}}`

// servePostsOnly sends url to the /v1/users/{handle}/posts-only handler taken
// from v1Routes, so the test covers the route's own wiring.
func servePostsOnly(t *testing.T, rec *opRecorder, url string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Path == "/v1/users/{handle}/posts-only" {
			router.Get(rt.Path, rt.Handler)
		}
	}
	req := apiReq(http.MethodGet, url, hdr...)
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// TestPostsOnlyRoute checks the route reads UserOriginalsTimeline for the given
// user with the variables the x.com client's fetchUserOriginals sends, and
// sends sortByMostLiked only for sort=popular, as that client does.
func TestPostsOnlyRoute(t *testing.T) {
	cases := []struct {
		query string
		liked any
	}{
		{"", nil},
		{"?sort=popular", true},
		{"?sort=POPULAR", true},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t, body: postsOnlyBody}
		w := servePostsOnly(t, rec, "/v1/users/12/posts-only"+tc.query, "X-Count", "1")
		checkPostsOnlyTweets(t, w)
		if len(rec.ops) == 0 || rec.ops[0] != "UserOriginalsTimeline" {
			t.Fatalf("query %q: ops %v; want UserOriginalsTimeline", tc.query, rec.ops)
		}
		vars := rec.vars[0]
		got := []any{vars["userId"], vars["includePromotedContent"], vars["withQuickPromoteEligibilityTweetFields"], vars["sortByMostLiked"]}
		if want := []any{"12", true, true, tc.liked}; !slices.Equal(got, want) {
			t.Errorf("query %q: userId, includePromotedContent, withQuickPromoteEligibilityTweetFields, sortByMostLiked = %v; want %v", tc.query, got, want)
		}
	}
}

// checkPostsOnlyTweets asserts the answer is tweet 31 with cursor next-1.
func checkPostsOnlyTweets(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	var got struct {
		Data []struct {
			RestID string `json:"rest_id"`
		} `json:"data"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status %d body %s (decode: %v)", w.Code, w.Body.String(), err)
	}
	if len(got.Data) != 1 || got.Data[0].RestID != "31" || got.NextCursor != "next-1" {
		t.Errorf("answer %s; want tweet 31 and next_cursor next-1", w.Body.String())
	}
}

// TestPostsOnlyRefusesUnknownSort checks a sort value other than popular is
// refused with 400 and x.com is never asked.
func TestPostsOnlyRefusesUnknownSort(t *testing.T) {
	for _, sort := range []string{"likes", "recent", "popular,likes", "%00"} {
		rec := &opRecorder{t: t, body: postsOnlyBody}
		w := servePostsOnly(t, rec, "/v1/users/12/posts-only?sort="+sort)
		if w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
			t.Errorf("sort %q: status %d ops %v; want 400 and no upstream call", sort, w.Code, rec.ops)
		}
	}
}

// TestPostsOnlyRouteRaw checks the raw media type returns x.com's reply for the
// same op, user and order.
func TestPostsOnlyRouteRaw(t *testing.T) {
	rec := &opRecorder{t: t}
	url := "/v1/users/12/posts-only"
	w := servePostsOnly(t, rec, url+"?sort=popular", "Accept", mediaRaw, "X-Count", "1")
	checkRawReply(t, url, w, rec, "UserOriginalsTimeline", map[string]any{"userId": "12", "sortByMostLiked": true})
}
