package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// communityPostsBody is a Community post search reply reduced to its shape, on
// the page field the op answers on: one tweet, then a bottom cursor.
func communityPostsBody(page string) string {
	return `{"data":{"search_by_raw_query":{"` + page + `":{"timeline":{"instructions":[` +
		`{"type":"TimelineAddEntries","entries":[` +
		`{"entryId":"tweet-31","content":{"entryType":"TimelineTimelineItem","itemContent":{"itemType":"TimelineTweet",` +
		`"tweet_results":{"result":{"__typename":"Tweet","rest_id":"31",` +
		`"core":{"user_results":{"result":{"__typename":"User","rest_id":"12","core":{"screen_name":"alice","name":"Alice"},"legacy":{}}}},` +
		`"legacy":{"full_text":"Example post","id_str":"31","user_id_str":"12","conversation_id_str":"31"}}}}}},` +
		`{"entryId":"cursor-bottom-1","content":{"entryType":"TimelineTimelineCursor","cursorType":"Bottom","value":"next-1"}}` +
		`]}]}}}}}`
}

// serveCommunitySearch sends url to the /v1/search/community-posts handler taken
// from v1Routes, with no X-Account, so the read rotates as a plain caller's does.
func serveCommunitySearch(t *testing.T, rec *opRecorder, url string, hdr ...string) (*httptest.ResponseRecorder, *Server) {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Path == "/v1/search/community-posts" {
			router.Get(rt.Path, rt.Handler)
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, apiReq(http.MethodGet, url, hdr...))
	return w, s
}

// TestCommunityPostSearchRoute checks the route reads the op of the product,
// with the query as rawQuery (the variable the x.com web client sends), and
// answers the parsed tweets with the next cursor. No product is Latest.
func TestCommunityPostSearchRoute(t *testing.T) {
	cases := []struct{ query, op, page string }{
		{"", "GlobalCommunitiesLatestPostSearchTimeline", "communities_latest_posts_search_page"},
		{"&product=Latest", "GlobalCommunitiesLatestPostSearchTimeline", "communities_latest_posts_search_page"},
		{"&product=Top", "GlobalCommunitiesPostSearchTimeline", "communities_posts_search_page"},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t, body: communityPostsBody(tc.page)}
		w, _ := serveCommunitySearch(t, rec, "/v1/search/community-posts?q=golang%20lang:en"+tc.query, "X-Count", "1")
		checkPostsOnlyTweets(t, w)
		if len(rec.ops) != 1 || rec.ops[0] != tc.op || rec.vars[0]["rawQuery"] != "golang lang:en" {
			t.Errorf("query %q: ops %v vars %v; want one %s call with rawQuery %q", tc.query, rec.ops, rec.vars, tc.op, "golang lang:en")
		}
	}
}

// TestCommunityPostSearchRefusesBadInput checks a missing or blank q and a
// product other than Top or Latest are a 400 that never reaches x.com and
// leaves the account enabled and unlocked.
func TestCommunityPostSearchRefusesBadInput(t *testing.T) {
	for _, query := range []string{"", "?q=", "?q=%20%09", "?q=golang&product=Media", "?q=golang&product=top",
		"?q=golang&product=People"} {
		for _, accept := range []string{mediaJSON, mediaRaw} {
			rec := &opRecorder{t: t}
			url := "/v1/search/community-posts" + query
			w, s := serveCommunitySearch(t, rec, url, "Accept", accept)
			if w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
				t.Errorf("%s (%s): status %d ops %v; want 400 and no upstream call", url, accept, w.Code, rec.ops)
			}
			assertAccountUntouched(t, s)
			assertNoLocks(t, s, url)
		}
	}
}

// TestCommunityPostSearchRejectedQueryLocksNoAccount checks a query x.com
// rejects as having no search term (measured for "OR" and "-") is a 400 that
// leaves the rotating account enabled and unlocked, raw included.
func TestCommunityPostSearchRejectedQueryLocksNoAccount(t *testing.T) {
	body := `{"data":{"search_by_raw_query":{"communities_latest_posts_search_page":{}}},"errors":[{"code":214,` +
		`"kind":"Validation","message":"BadRequest: SearchQueryParsingException(ERROR_EMPTY_QUERY)",` +
		`"path":["search_by_raw_query","communities_latest_posts_search_page"],"source":"Client"}]}`
	for url, accept := range map[string]string{"/v1/search/community-posts?q=OR": mediaJSON, "/v1/search/community-posts?q=-": mediaRaw} {
		w, s := serveCommunitySearch(t, &opRecorder{t: t, body: body}, url, "Accept", accept)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s (%s): status %d body %s; want 400", url, accept, w.Code, w.Body.String())
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, url)
	}
}
