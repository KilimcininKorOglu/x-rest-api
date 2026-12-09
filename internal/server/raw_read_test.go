package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"reflect"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// rawUpstreamBody answers every op: a user for the handle lookups, and a reply
// no list parser reads items from, so a parsed answer is an empty list, never
// this object.
const rawUpstreamBody = `{"data":{"user":{"result":{"__typename":"User","rest_id":"12",` +
	`"core":{"screen_name":"alice","name":"Alice"},"legacy":{"screen_name":"alice","name":"Alice"}}}}}`

// opRecorder stands in for x.com: it answers the op's byOp entry, else body
// (rawUpstreamBody when empty), with HTTP 200 and records each op name with its GraphQL variables, read from
// the query or the JSON body.
type opRecorder struct {
	tls_client.HttpClient
	t    *testing.T
	body string
	byOp map[string]string // reply per op name; an op not in it gets body
	ops  []string
	vars []map[string]any
	// anyRequest takes requests that carry no GraphQL variables (REST,
	// syndication, page loads) and records them with nil variables.
	anyRequest bool
}

func (o *opRecorder) Do(req *fhttp.Request) (*fhttp.Response, error) {
	var vars map[string]any
	if !o.anyRequest {
		v, err := requestVars(req)
		if err != nil {
			o.t.Fatalf("variables of %s: %v", req.URL, err)
		}
		vars = v
	}
	op := path.Base(req.URL.Path)
	o.ops = append(o.ops, op)
	o.vars = append(o.vars, vars)
	body := o.byOp[op]
	if body == "" {
		body = o.body
	}
	if body == "" {
		body = rawUpstreamBody
	}
	return &fhttp.Response{StatusCode: http.StatusOK, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// requestVars reads the GraphQL variables of a GET (query) or POST (body) call.
func requestVars(req *fhttp.Request) (map[string]any, error) {
	raw := []byte(req.URL.Query().Get("variables"))
	if len(raw) == 0 && req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		var envelope struct {
			Variables json.RawMessage `json:"variables"`
		}
		if err := json.Unmarshal(body, &envelope); err != nil {
			return nil, err
		}
		raw = envelope.Variables
	}
	var vars map[string]any
	return vars, json.Unmarshal(raw, &vars)
}

// rawServer returns a server whose only account is alice and whose x.com is rec.
func rawServer(t *testing.T, rec *opRecorder) *Server {
	t.Helper()
	st := openPoolStore(t)
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	if _, err := st.CreateAccount("alice", "token", "ct0", true); err != nil {
		t.Fatalf("create account: %v", err)
	}
	return NewServer(st, xapi.NewSessionWithClient(rec, "pinned"))
}

// rawReadCases are list and lookup routes that offer the raw media type, each
// with the op and variables its parsed read sends.
var rawReadCases = []struct {
	pattern, url, op string
	vars             map[string]any
}{
	{"/v1/users/{handle}/lists", "/v1/users/12/lists", "ListOwnerships",
		map[string]any{"userId": "12", "isListMemberTargetUserId": "12"}},
	{"/v1/users/{handle}/lists/memberships", "/v1/users/12/lists/memberships", "ListMemberships",
		map[string]any{"userId": "12"}},
	{"/v1/users/{handle}/articles", "/v1/users/12/articles", "ArticleEntitiesSlice",
		map[string]any{"userId": "12", "lifecycle": "Published"}},
	{"/v1/users/{handle}/mentions", "/v1/users/12/mentions", "SearchTimeline",
		map[string]any{"rawQuery": "@alice", "querySource": "typed_query", "product": "Latest"}},
	{"/v1/tweets/{tweetId}/quotes", "/v1/tweets/30/quotes", "SearchTimeline",
		map[string]any{"rawQuery": "quoted_tweet_id:30", "querySource": "typed_query", "product": "Latest"}},
	{"/v1/tweets/{tweetId}/hidden", "/v1/tweets/30/hidden", "ModeratedTimeline",
		map[string]any{"rootTweetId": "30"}},
	{"/v1/users/{handle}/article-tweets", "/v1/users/12/article-tweets", "UserArticlesTweets",
		map[string]any{"userId": "12", "includePromotedContent": true}},
	{"/v1/users/{handle}/posts-only", "/v1/users/12/posts-only", "UserOriginalsTimeline",
		map[string]any{"userId": "12", "includePromotedContent": true, "withQuickPromoteEligibilityTweetFields": true}},
	{"/v1/users/{handle}/posts-only/popular", "/v1/users/12/posts-only/popular", "UserOriginalsTimeline",
		map[string]any{"userId": "12", "sortByMostLiked": true}},
	{"/v1/tweets/{tweetId}/replies/{sort}", "/v1/tweets/30/replies/likes", "TweetDetail",
		map[string]any{"focalTweetId": "30", "rankingMode": "Likes"}},
	{"/v1/me/home/following", "/v1/me/home/following", "HomeLatestTimeline",
		map[string]any{}},
	{"/v1/topics/{topicId}", "/v1/topics/12", "TopicByRestId",
		map[string]any{"topicId": "12"}},
	{"/v1/communities/{communityId}", "/v1/communities/12", "CommunityByRestId",
		map[string]any{"communityId": "12"}},
	{"/v1/community-notes/{noteId}", "/v1/community-notes/40", "BirdwatchFetchOneNote",
		map[string]any{"note_id": "40"}},
	{"/v1/community-notes/contributors/{alias}", "/v1/community-notes/contributors/calm-blue-heron", "BirdwatchFetchBirdwatchProfile",
		map[string]any{"alias": "calm-blue-heron"}},
	{"/v1/community-notes/contributors/{alias}/notes", "/v1/community-notes/contributors/calm-blue-heron/notes", "BirdwatchFetchContributorNotesSlice",
		map[string]any{"alias": "calm-blue-heron"}},
	{"/v1/community-notes/timeline", "/v1/community-notes/timeline", "BirdwatchFetchGlobalTimeline",
		map[string]any{}},
	{"/v1/community-notes/public-data", "/v1/community-notes/public-data", "BirdwatchFetchPublicData",
		map[string]any{}},
	{"/v1/trends/ai/{trendId}", "/v1/trends/ai/12", "AiTrendByRestId",
		map[string]any{"trendId": "12"}},
	{"/v1/trends/stories", "/v1/trends/stories", "useStoryTopicQuery",
		map[string]any{"rest_id": "Top Stories", "limit": float64(1)}},
	{"/v1/trends/stories/{topic}", "/v1/trends/stories/News", "useStoryTopicQuery",
		map[string]any{"rest_id": "News", "limit": float64(1)}},
	{"/v1/calls/calendars", "/v1/calls/calendars", "externalCalendarLinksList",
		map[string]any{}},
}

// rawFilteredCases are POST reads that offer the raw media type, each with the
// body it sends and the op and variables its parsed read sends.
var rawFilteredCases = []struct {
	pattern, url, body, op string
	vars                   map[string]any
}{
	{"/v1/tweets/search", "/v1/tweets/search", `{"q":"golang","product":"Top"}`, "SearchTimeline",
		map[string]any{"rawQuery": "golang", "querySource": "typed_query", "product": "Top"}},
	{"/v1/users/search", "/v1/users/search", `{"q":"golang"}`, "SearchTimeline",
		map[string]any{"rawQuery": "golang", "product": "People"}},
	{"/v1/communities/tweets/search", "/v1/communities/tweets/search", `{"q":"golang","product":"Top"}`, "GlobalCommunitiesPostSearchTimeline",
		map[string]any{"rawQuery": "golang"}},
	{"/v1/users/lookup", "/v1/users/lookup", `{"ids":["12","13"]}`, "UsersByRestIds",
		map[string]any{"userIds": []any{"12", "13"}}},
	{"/v1/tweets/lookup", "/v1/tweets/lookup", `{"ids":["30"]}`, "TweetResultsByRestIds",
		map[string]any{"tweetIds": []any{"30"}}},
	{"/v1/calls/search", "/v1/calls/search", `{"from":1796940000,"to":1796943600}`, "scheduledCallsApiList",
		map[string]any{"fromMin": "29949000", "toMin": "29949060"}},
	{"/v1/users/{handle}/calls/search", "/v1/users/12/calls/search", `{"from":1796940000,"to":1796943600}`, "scheduledCallsApiListUser",
		map[string]any{"restId": "12", "fromMin": "29949000", "toMin": "29949060"}},
	{"/v1/calls/people/search", "/v1/calls/people/search", `{"q":"al"}`, "scheduledCallsApiSearchPeople",
		map[string]any{"query": "al", "count": float64(1)}},
}

// TestFilteredReadsHonorRaw checks each POST read in rawFilteredCases answers
// the raw media type with x.com's unparsed reply, built from the body.
func TestFilteredReadsHonorRaw(t *testing.T) {
	for _, tc := range rawFilteredCases {
		rec := &opRecorder{t: t}
		w, _ := serveRead(t, rec, []string{tc.pattern}, tc.url, tc.body, "Accept", mediaRaw, "X-Count", "1", "X-Account", "alice")
		checkRawReply(t, tc.url, w, rec, tc.op, tc.vars)
	}
}

// TestListReadsHonorRaw checks each route in rawReadCases answers the raw media
// type with x.com's unparsed reply, sending the op and variables its parsed read
// sends, with X-Count 1 passed through where the route takes a count. Before,
// some of them ignored raw and returned the parsed list.
func TestListReadsHonorRaw(t *testing.T) {
	for _, tc := range rawReadCases {
		rec := &opRecorder{t: t}
		router := chi.NewRouter()
		for _, rt := range rawServer(t, rec).v1Routes() {
			if rt.Method == http.MethodGet && rt.Path == tc.pattern {
				router.Get(rt.Path, rt.Handler)
			}
		}
		req := apiReq(http.MethodGet, tc.url, "Accept", mediaRaw, "X-Count", "1", "X-Account", "alice")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		checkRawReply(t, tc.url, w, rec, tc.op, tc.vars)
	}
}

// checkRawReply asserts the answer carries x.com's reply as is, and the last
// upstream call was op with every variable in want.
func checkRawReply(t *testing.T, url string, w *httptest.ResponseRecorder, rec *opRecorder, op string, want map[string]any) {
	t.Helper()
	var got struct {
		Data map[string]any `json:"data"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Data["data"] == nil {
		t.Errorf("%s: status %d body %s; want x.com's reply under data", url, w.Code, w.Body.String())
		return
	}
	last := len(rec.ops) - 1
	if last < 0 || rec.ops[last] != op {
		t.Errorf("%s: ops %v; want %s last", url, rec.ops, op)
		return
	}
	for k, v := range want {
		if !reflect.DeepEqual(rec.vars[last][k], v) {
			t.Errorf("%s: %s = %v; want %v", url, k, rec.vars[last][k], v)
		}
	}
}
