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
}

func (o *opRecorder) Do(req *fhttp.Request) (*fhttp.Response, error) {
	vars, err := requestVars(req)
	if err != nil {
		o.t.Fatalf("variables of %s: %v", req.URL, err)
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

// TestListReadsHonorRaw checks the list routes that document ?raw=true answer
// with x.com's unparsed reply, sending the op and variables their parsed read
// sends. Before, they ignored raw and returned the parsed list.
// articleTweets serves /v1/users/{handle}/article-tweets with the handler its
// v1Routes row builds.
func articleTweets(s *Server, w http.ResponseWriter, r *http.Request) {
	s.readTweets("handle", "UserArticlesTweets", (*xapi.XClient).UserArticleTweets)(w, r)
}

func TestListReadsHonorRaw(t *testing.T) {
	cases := []struct {
		pattern, url, op string
		handler          func(*Server, http.ResponseWriter, *http.Request)
		vars             map[string]any
	}{
		{"/v1/users/{handle}/lists", "/v1/users/12/lists", "ListOwnerships", (*Server).userLists,
			map[string]any{"userId": "12", "isListMemberTargetUserId": "12"}},
		{"/v1/users/{handle}/lists/memberships", "/v1/users/12/lists/memberships", "ListMemberships", (*Server).userListMemberships,
			map[string]any{"userId": "12"}},
		{"/v1/users/{handle}/articles", "/v1/users/12/articles", "ArticleEntitiesSlice", (*Server).userArticles,
			map[string]any{"userId": "12", "lifecycle": "Published"}},
		{"/v1/users/{handle}/mentions", "/v1/users/12/mentions", "SearchTimeline", (*Server).userMentions,
			map[string]any{"rawQuery": "@alice", "querySource": "typed_query", "product": "Latest"}},
		{"/v1/tweets/{id}/quotes", "/v1/tweets/30/quotes", "SearchTimeline", (*Server).tweetQuotes,
			map[string]any{"rawQuery": "quoted_tweet_id:30", "querySource": "typed_query", "product": "Latest"}},
		{"/v1/tweets/{id}/hidden", "/v1/tweets/30/hidden", "ModeratedTimeline", (*Server).hiddenReplies,
			map[string]any{"rootTweetId": "30"}},
		{"/v1/users/{handle}/article-tweets", "/v1/users/12/article-tweets", "UserArticlesTweets", articleTweets,
			map[string]any{"userId": "12", "includePromotedContent": true}},
		{"/v1/users/{handle}/posts-only", "/v1/users/12/posts-only", "UserOriginalsTimeline", (*Server).userOriginals,
			map[string]any{"userId": "12", "includePromotedContent": true, "withQuickPromoteEligibilityTweetFields": true}},
		{"/v1/topics/{id}", "/v1/topics/12", "TopicByRestId", (*Server).topicInfo,
			map[string]any{"topicId": "12"}},
		{"/v1/communities/{id}", "/v1/communities/12", "CommunityByRestId", (*Server).communityInfo,
			map[string]any{"communityId": "12"}},
		{"/v1/search/community-posts", "/v1/search/community-posts?q=golang&product=Top", "GlobalCommunitiesPostSearchTimeline",
			(*Server).searchCommunityPosts, map[string]any{"rawQuery": "golang"}},
		{"/v1/community-notes/{id}", "/v1/community-notes/40", "BirdwatchFetchOneNote", (*Server).communityNote,
			map[string]any{"note_id": "40"}},
		{"/v1/community-notes/contributors/{alias}", "/v1/community-notes/contributors/calm-blue-heron", "BirdwatchFetchBirdwatchProfile",
			(*Server).noteContributor, map[string]any{"alias": "calm-blue-heron"}},
		{"/v1/community-notes/contributors/{alias}/notes", "/v1/community-notes/contributors/calm-blue-heron/notes", "BirdwatchFetchContributorNotesSlice",
			(*Server).contributorNotes, map[string]any{"alias": "calm-blue-heron"}},
		{"/v1/community-notes/timeline", "/v1/community-notes/timeline", "BirdwatchFetchGlobalTimeline", (*Server).notesTimeline,
			map[string]any{}},
		{"/v1/community-notes/public-data", "/v1/community-notes/public-data", "BirdwatchFetchPublicData", (*Server).notesPublicData,
			map[string]any{}},
		{"/v1/trends/ai/{id}", "/v1/trends/ai/12", "AiTrendByRestId", (*Server).aiTrend,
			map[string]any{"trendId": "12"}},
		{"/v1/trends/stories", "/v1/trends/stories?topic=News", "useStoryTopicQuery", (*Server).aiStories,
			map[string]any{"rest_id": "News", "limit": float64(1)}},
		{"/v1/calls", "/v1/calls?from=1796940000&to=1796943600", "scheduledCallsApiList", (*Server).getCalls,
			map[string]any{"fromMin": "29949000", "toMin": "29949060"}},
		{"/v1/users/{handle}/calls", "/v1/users/12/calls?from=1796940000&to=1796943600", "scheduledCallsApiListUser", (*Server).userCalls,
			map[string]any{"restId": "12", "fromMin": "29949000", "toMin": "29949060"}},
		{"/v1/calls/people", "/v1/calls/people?q=al", "scheduledCallsApiSearchPeople", (*Server).callPeople,
			map[string]any{"query": "al", "count": float64(1)}},
		{"/v1/calls/calendars", "/v1/calls/calendars", "externalCalendarLinksList", (*Server).calendarLinks,
			map[string]any{}},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t}
		s := rawServer(t, rec)
		router := chi.NewRouter()
		router.Get(tc.pattern, func(w http.ResponseWriter, r *http.Request) { tc.handler(s, w, r) })
		sep := "?"
		if strings.Contains(tc.url, "?") {
			sep = "&"
		}
		req := httptest.NewRequest(http.MethodGet, tc.url+sep+"raw=true&count=1", nil)
		req.Header.Set("X-Account", "alice")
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
