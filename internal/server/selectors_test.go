package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// serveFull sends a GET for target through the full /v1 router, with the read
// key, alice pinned and the raw media type, so the reply holds x.com's body.
func serveFull(t *testing.T, rec *opRecorder, target string) (*httptest.ResponseRecorder, *Server) {
	t.Helper()
	h, s := fullRouter(t, rec)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, apiReq(http.MethodGet, target, "Authorization", "Bearer k-read", "X-Account", "alice", "Accept", mediaRaw))
	return w, s
}

// TestFreeTextSegmentsAreDecodedOnce checks a story topic and a trend category
// reach x.com as the caller wrote them before escaping them for the path, so
// an escaped slash, quote or space is one character, and an escaped % is not
// decoded a second time. A + in a path is a plus, not a space.
func TestFreeTextSegmentsAreDecodedOnce(t *testing.T) {
	cases := []struct{ target, op, key, want string }{
		{"/v1/trends/stories/a%2Fb", "useStoryTopicQuery", "rest_id", "a/b"},
		{"/v1/trends/stories/Top%20Stories", "useStoryTopicQuery", "rest_id", "Top Stories"},
		{"/v1/trends/stories/a%27b", "useStoryTopicQuery", "rest_id", "a'b"},
		{"/v1/trends/stories/%2541", "useStoryTopicQuery", "rest_id", "%41"},
		{"/v1/trends/stories/100%25", "useStoryTopicQuery", "rest_id", "100%"},
		{"/v1/trends/stories/a%2Fb%2541", "useStoryTopicQuery", "rest_id", "a/b%41"},
		{"/v1/trends/categories/VGltZWxpbmU6%2FEx+ample%3D%3D", "GenericTimelineById", "timelineId", "VGltZWxpbmU6/Ex+ample=="},
		{"/v1/trends/categories/VGltZWxpbmU6Ex+ample", "GenericTimelineById", "timelineId", "VGltZWxpbmU6Ex+ample"},
	}
	for _, c := range cases {
		rec := &opRecorder{t: t}
		w, _ := serveFull(t, rec, c.target)
		checkRawReply(t, c.target, w, rec, c.op, map[string]any{c.key: c.want})
	}
}

// TestRepliesSortPicksTheRanking checks the bare /replies reads in relevance
// order, the x.com client's default, and each /replies/{sort} sends the
// ranking x.com names that order with.
func TestRepliesSortPicksTheRanking(t *testing.T) {
	cases := []struct{ target, want string }{
		{"/v1/tweets/30/replies", "Relevance"},
		{"/v1/tweets/30/replies/relevance", "Relevance"},
		{"/v1/tweets/30/replies/recency", "Recency"},
		{"/v1/tweets/30/replies/likes", "Likes"},
	}
	for _, c := range cases {
		rec := &opRecorder{t: t}
		w, _ := serveFull(t, rec, c.target)
		checkRawReply(t, c.target, w, rec, "TweetDetail", map[string]any{"focalTweetId": "30", "rankingMode": c.want})
	}
}

// TestRepliesRefuseUnknownSort checks a sort other than relevance, recency or
// likes, written exactly so, is a 400 with no x.com call and no change to the
// account.
func TestRepliesRefuseUnknownSort(t *testing.T) {
	for _, sort := range []string{"Likes", "RECENCY", "top", "latest", "likes%20", "%00"} {
		rec := &opRecorder{t: t}
		target := "/v1/tweets/30/replies/" + sort
		w, s := serveFull(t, rec, target)
		if w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
			t.Errorf("%s: status %d ops %v; want 400 and no x.com call", target, w.Code, rec.ops)
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, target)
	}
}
