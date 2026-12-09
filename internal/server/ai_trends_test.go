package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// aiTrendBody is an AiTrendByRestId reply for a real story, with synthetic
// values. Latest is listed before Top, as x.com may order them either way.
const aiTrendBody = `{"data":{"ai_trend_by_rest_id":{"rest_id":"12","result":{"rest_id":"12",` +
	`"contexts":{"topics":["Technology"]},"page":{"article":{"article_text":{"entities":[],"text":"People compare notes."},` +
	`"title":"New Phone Draws Reviews"},"disclaimer":"A summary of posts on X.",` +
	`"post_timelines":[{"label":"Latest","post_timeline":{"id":"TGF0ZXN0"}},{"label":"Top","post_timeline":{"id":"VG9w"}}]}}}}}`

// unknownAITrendBody is x.com's reply for an id it has no story for (measured
// on 0, int64 max and a real id plus one): 200, no errors, only rest_id.
const unknownAITrendBody = `{"data":{"ai_trend_by_rest_id":{"rest_id":"7","result":{"rest_id":"7"}}}}`

// placeholderAITrendBody is x.com's reply for id 1 (measured): a story with an
// empty title and text that still names Top and Latest timelines.
const placeholderAITrendBody = `{"data":{"ai_trend_by_rest_id":{"rest_id":"7","result":{"rest_id":"7",` +
	`"contexts":{"topics":["hello"]},"page":{"article":{"article_text":{"entities":[],"text":""},"title":""},` +
	`"disclaimer":"A summary of posts on X.",` +
	`"post_timelines":[{"label":"Top","post_timeline":{"id":"VG9w"}},{"label":"Latest","post_timeline":{"id":"TGF0ZXN0"}}]}}}}}`

// storyRouteBody is a useStoryTopicQuery reply with one synthetic story.
const storyRouteBody = `{"data":{"story_topic":{"id":"U3Rvcnk=","stories":{"items":[` +
	`{"trend_results":{"id":"QQ==","result":{"__typename":"AiTrend","core":{"category":"News","created_at_ms":1700000000000,` +
	`"hook":"A teaser.","name":"Example Story"},"id":"Qg==","post_count":"5","rest_id":"21","social_proof":[]}}}]}}}}`

// serveAITrends sends url to the trend route rows of v1Routes and returns the
// reply and the server. It sends no X-Account: the read rotates, and only a
// rotating read locks an account on an upstream 404.
func serveAITrends(t *testing.T, rec *opRecorder, target string, hdr ...string) (*httptest.ResponseRecorder, *Server) {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		switch rt.Path {
		case "/v1/trends/ai/{trendId}", "/v1/trends/ai/{trendId}/posts", "/v1/trends/ai/{trendId}/posts/latest",
			"/v1/trends/stories", "/v1/trends/stories/{topic}":
			router.Get(rt.Path, rt.Handler)
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, apiReq(http.MethodGet, target, hdr...))
	return w, s
}

// TestAITrendRoute checks the route reads AiTrendByRestId with the trendId the
// x.com client sends and answers with the typed story.
func TestAITrendRoute(t *testing.T) {
	rec := &opRecorder{t: t, body: aiTrendBody}
	w, _ := serveAITrends(t, rec, "/v1/trends/ai/12")
	if len(rec.ops) != 1 || rec.ops[0] != "AiTrendByRestId" || rec.vars[0]["trendId"] != "12" {
		t.Fatalf("ops %v vars %v; want one AiTrendByRestId call with trendId 12", rec.ops, rec.vars)
	}
	var got struct {
		Data xapi.AITrend `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status %d body %s (decode: %v)", w.Code, w.Body.String(), err)
	}
	want := xapi.AITrend{ID: "12", Title: "New Phone Draws Reviews", Summary: "People compare notes.",
		Topics: []string{"Technology"}, Disclaimer: "A summary of posts on X.", TopTimelineID: "VG9w", LatestTimelineID: "TGF0ZXN0"}
	if !reflect.DeepEqual(got.Data, want) {
		t.Errorf("data = %+v; want %+v", got.Data, want)
	}
}

// TestAITrendRouteUnknownID checks an id x.com has no story for is a 404 that
// leaves the account enabled and unlocked, while the raw reply stays x.com's
// 200, as for other unknown ids.
func TestAITrendRouteUnknownID(t *testing.T) {
	rec := &opRecorder{t: t, body: unknownAITrendBody}
	w, s := serveAITrends(t, rec, "/v1/trends/ai/7")
	if w.Code != http.StatusNotFound {
		t.Errorf("parsed: status %d body %s; want 404", w.Code, w.Body.String())
	}
	assertAccountUntouched(t, s)
	assertNoLocks(t, s, "/v1/trends/ai/7")
	if w, _ := serveAITrends(t, rec, "/v1/trends/ai/7", "Accept", mediaRaw); w.Code != http.StatusOK {
		t.Errorf("raw: status %d body %s; want 200", w.Code, w.Body.String())
	}
}

// TestAITrendRoutesRefuseBadIDs checks a story id that is not a numeric id is
// refused with 400 before any upstream call, on both story routes.
func TestAITrendRoutesRefuseBadIDs(t *testing.T) {
	for _, target := range []string{
		"/v1/trends/ai/abc", "/v1/trends/ai/-1", "/v1/trends/ai/99999999999999999999",
		"/v1/trends/ai/abc/posts", "/v1/trends/ai/1%2F2/posts", "/v1/trends/ai/abc/posts/latest",
	} {
		rec := &opRecorder{t: t, body: aiTrendBody}
		w, s := serveAITrends(t, rec, target)
		if w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
			t.Errorf("%s: status %d ops %v; want 400 and no upstream call", target, w.Code, rec.ops)
		}
		assertNoLocks(t, s, target)
	}
}

// TestAITrendPostsReadTheTabTimeline checks the posts routes read the story,
// then the timeline x.com labels Top (/posts) or Latest (/posts/latest), and
// answer its tweets.
func TestAITrendPostsReadTheTabTimeline(t *testing.T) {
	cases := []struct{ query, timeline string }{
		{"", "VG9w"},
		{"/latest", "TGF0ZXN0"},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t, byOp: map[string]string{"AiTrendByRestId": aiTrendBody, "GenericTimelineById": postsOnlyBody}}
		target := "/v1/trends/ai/12/posts" + tc.query
		w, _ := serveAITrends(t, rec, target)
		checkStoryThenTimeline(t, target, rec, tc.timeline)
		var got struct {
			Data []xapi.Tweet `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK || len(got.Data) != 1 || got.Data[0].RestID != "31" {
			t.Errorf("%s: status %d body %s (decode: %v); want tweet 31", target, w.Code, w.Body.String(), err)
		}
	}
}

// checkStoryThenTimeline asserts the first upstream call read story 12 and
// every later one (paginate may read past the first page) read timeline.
func checkStoryThenTimeline(t *testing.T, target string, rec *opRecorder, timeline string) {
	t.Helper()
	if len(rec.ops) < 2 || rec.ops[0] != "AiTrendByRestId" || rec.vars[0]["trendId"] != "12" {
		t.Errorf("%s: ops %v vars %v; want AiTrendByRestId with trendId 12, then the timeline", target, rec.ops, rec.vars)
		return
	}
	for i := 1; i < len(rec.ops); i++ {
		if rec.ops[i] != "GenericTimelineById" || rec.vars[i]["timelineId"] != timeline {
			t.Errorf("%s: call %d is %s %v; want GenericTimelineById with timelineId %s", target, i, rec.ops[i], rec.vars[i], timeline)
		}
	}
}

// TestAITrendPostsHaveNoOtherTab checks latest is the only tab suffix, matched
// exactly: any other suffix is a 404 with no upstream call.
func TestAITrendPostsHaveNoOtherTab(t *testing.T) {
	for _, tab := range []string{"media", "top", "Latest", "LATEST", "latest%20", "%00"} {
		rec := &opRecorder{t: t, body: aiTrendBody}
		target := "/v1/trends/ai/12/posts/" + tab
		w, s := serveAITrends(t, rec, target)
		if w.Code != http.StatusNotFound || len(rec.ops) != 0 {
			t.Errorf("%s: status %d ops %v; want 404 and no upstream call", target, w.Code, rec.ops)
		}
		assertNoLocks(t, s, target)
	}
}

// TestAITrendPostsUnknownID checks the posts of an id x.com has no story for
// are a 404 after the one story read, with no timeline read, the account
// enabled and no lock. x.com still names timelines for some unknown ids.
func TestAITrendPostsUnknownID(t *testing.T) {
	for name, body := range map[string]string{"rest_id only": unknownAITrendBody, "placeholder": placeholderAITrendBody} {
		rec := &opRecorder{t: t, body: body}
		w, s := serveAITrends(t, rec, "/v1/trends/ai/7/posts")
		if w.Code != http.StatusNotFound || !reflect.DeepEqual(rec.ops, []string{"AiTrendByRestId"}) {
			t.Errorf("%s: status %d ops %v; want 404 after one AiTrendByRestId call", name, w.Code, rec.ops)
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, "/v1/trends/ai/7/posts")
	}
}

// TestAITrendPostsRaw checks the raw media type answers with x.com's timeline
// reply for the tab's timeline id.
func TestAITrendPostsRaw(t *testing.T) {
	rec := &opRecorder{t: t, byOp: map[string]string{"AiTrendByRestId": aiTrendBody, "GenericTimelineById": postsOnlyBody}}
	target := "/v1/trends/ai/12/posts/latest"
	w, _ := serveAITrends(t, rec, target, "Accept", mediaRaw)
	checkRawReply(t, target, w, rec, "GenericTimelineById", map[string]any{"timelineId": "TGF0ZXN0"})
}

// TestStoriesRoute checks the topic and count reach x.com as rest_id and
// limit, Top Stories and 40 by default, and the reply holds the typed stories.
// The topic is sent as given, so a name with quotes or & stays one value.
func TestStoriesRoute(t *testing.T) {
	cases := []struct {
		query, count, topic string
		limit               float64
	}{
		{"", "", "Top Stories", 40},
		{"/News", "250", "News", 250},
		{"/" + url.PathEscape(`a"b&c`), "1", `a"b&c`, 1},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t, body: storyRouteBody}
		target := "/v1/trends/stories" + tc.query
		w, _ := serveAITrends(t, rec, target, "X-Count", tc.count)
		if len(rec.ops) != 1 || rec.ops[0] != "useStoryTopicQuery" || rec.vars[0]["rest_id"] != tc.topic || rec.vars[0]["limit"] != tc.limit {
			t.Errorf("%s: ops %v vars %v; want useStoryTopicQuery with rest_id %q and limit %v", target, rec.ops, rec.vars, tc.topic, tc.limit)
		}
		var got struct {
			Data []xapi.AIStory `json:"data"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK || len(got.Data) != 1 || got.Data[0].TrendID != "21" {
			t.Errorf("%s: status %d body %s (decode: %v); want story 21", target, w.Code, w.Body.String(), err)
		}
	}
}

// TestStoriesRefuseBadCount checks an X-Count outside 1 to 250, or not a whole
// number, is a 400 that names the maximum, with no upstream call.
func TestStoriesRefuseBadCount(t *testing.T) {
	for _, count := range []string{"0", "-1", "251", "1000000000000", "abc", "1.5", "1 2"} {
		rec := &opRecorder{t: t, body: storyRouteBody}
		target := "/v1/trends/stories"
		w, s := serveAITrends(t, rec, target, "X-Count", count)
		if w.Code != http.StatusBadRequest || len(rec.ops) != 0 || !strings.Contains(w.Body.String(), "250") {
			t.Errorf("X-Count %q: status %d body %s ops %v; want 400 naming 250 and no upstream call", count, w.Code, w.Body.String(), rec.ops)
		}
		assertNoLocks(t, s, target)
	}
}
