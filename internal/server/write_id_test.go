package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
)

// idWrite is a write route that takes a numeric resource id; url holds %s
// where the id goes.
type idWrite struct {
	method, url, body string
}

var idWrites = []idWrite{
	{http.MethodPatch, "/v1/lists/%s", `{"name":"x"}`},
	{http.MethodDelete, "/v1/lists/%s", ""},
	{http.MethodPost, "/v1/lists/%s/members", `{"user_id":"12"}`},
	{http.MethodDelete, "/v1/lists/%s/members/12", ""},
	{http.MethodPost, "/v1/lists/%s/mute", ""},
	{http.MethodDelete, "/v1/lists/%s/mute", ""},
	{http.MethodPost, "/v1/lists/%s/subscription", ""},
	{http.MethodDelete, "/v1/lists/%s/subscription", ""},
	{http.MethodPost, "/v1/communities/%s/membership", ""},
	{http.MethodDelete, "/v1/communities/%s/membership", ""},
	{http.MethodDelete, "/v1/tweets/%s", ""},
	{http.MethodPost, "/v1/tweets/%s/like", ""},
	{http.MethodDelete, "/v1/tweets/%s/like", ""},
	{http.MethodPost, "/v1/tweets/%s/retweet", ""},
	{http.MethodDelete, "/v1/tweets/%s/retweet", ""},
	{http.MethodPost, "/v1/tweets/%s/bookmark", ""},
	{http.MethodDelete, "/v1/tweets/%s/bookmark", ""},
	{http.MethodPost, "/v1/tweets/%s/pin", ""},
	{http.MethodDelete, "/v1/tweets/%s/pin", ""},
	{http.MethodPost, "/v1/tweets/%s/hide", ""},
	{http.MethodDelete, "/v1/tweets/%s/hide", ""},
	{http.MethodPut, "/v1/tweets/%s/reply-settings", `{"reply_settings":"following"}`},
	{http.MethodPatch, "/v1/me/drafts/%s", `{"text":"x"}`},
	{http.MethodDelete, "/v1/me/drafts/%s", ""},
	{http.MethodPatch, "/v1/me/scheduled-tweets/%s", `{"text":"x","execute_at":4102444800}`},
	{http.MethodDelete, "/v1/me/scheduled-tweets/%s", ""},
	{http.MethodDelete, "/v1/community-notes/%s", ""},
	{http.MethodPost, "/v1/community-notes/%s/rating", `{"tweet_id":"12","helpfulness":"Helpful"}`},
	{http.MethodDelete, "/v1/community-notes/%s/rating", ""},
	{http.MethodPatch, "/v1/me/bookmarks/folders/%s", `{"name":"x"}`},
	{http.MethodDelete, "/v1/me/bookmarks/folders/%s", ""},
	{http.MethodPost, "/v1/me/bookmarks/folders/%s/tweets/20", ""},
	{http.MethodDelete, "/v1/me/bookmarks/folders/%s/tweets/20", ""},
	{http.MethodPatch, "/v1/calls/%s", `{"scope":"ALL","title":"x"}`},
	{http.MethodPost, "/v1/calls/%s/cancellations", `{"scope":"ALL"}`},
	{http.MethodPost, "/v1/calls/%s/rsvp", `{"scope":"ALL","status":"ACCEPTED"}`},
	{http.MethodPut, "/v1/calls/%s/reminder", `{"scope":"ALL","minutes":15}`},
	{http.MethodPut, "/v1/calls/%s/metadata", `{"scope":"ALL","color":"BLUE"}`},
}

// writeIDServer is rawServer with writes switched on, so a write that passes
// its id check reaches x.com through rec.
func writeIDServer(t *testing.T, rec *opRecorder) *Server {
	t.Helper()
	s := rawServer(t, rec)
	if err := s.store.SetSetting(store.SettingEnableWrites, "true"); err != nil {
		t.Fatalf("set enable_writes: %v", err)
	}
	return s
}

// sendWrite sends one write through every v1Routes handler, with a key that
// may write and the account pinned.
func sendWrite(t *testing.T, s *Server, method, url, body string) *httptest.ResponseRecorder {
	t.Helper()
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		router.Method(rt.Method, rt.Path, rt.Handler)
	}
	req, ri := withReqInfo(httptest.NewRequest(method, url, strings.NewReader(body)))
	ri.apiKey = &store.APIKey{CanWrite: true}
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// expectRefused checks a write was answered 400 without a call to x.com and
// left the account enabled.
func expectRefused(t *testing.T, s *Server, rec *opRecorder, w *httptest.ResponseRecorder, label string) {
	t.Helper()
	if w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
		t.Errorf("%s: status %d ops %v body %s, want 400 and no x.com call", label, w.Code, rec.ops, w.Body.String())
	}
	assertAccountUntouched(t, s)
}

// TestWritesRefuseBadID checks every write keyed on a numeric id answers 400
// before any account is used when the id is not one. x.com cannot parse such
// an id and answers with an error and no data, which these writes reported as
// a success.
func TestWritesRefuseBadID(t *testing.T) {
	for _, wr := range idWrites {
		for _, id := range []string{"abc", "12a", "-5", "%2B12", "%00", "9223372036854775808"} {
			rec := &opRecorder{t: t, body: `{"data":{}}`}
			s := writeIDServer(t, rec)
			url := fmt.Sprintf(wr.url, id)
			expectRefused(t, s, rec, sendWrite(t, s, wr.method, url, wr.body), wr.method+" "+url)
		}
	}
}

// TestWritesAcceptNumericID checks the id check lets a numeric id through to
// x.com.
func TestWritesAcceptNumericID(t *testing.T) {
	for _, wr := range idWrites {
		rec := &opRecorder{t: t, body: `{"data":{}}`}
		s := writeIDServer(t, rec)
		url := fmt.Sprintf(wr.url, "40")
		w := sendWrite(t, s, wr.method, url, wr.body)
		if len(rec.ops) == 0 {
			t.Errorf("%s %s: status %d body %s, want a call to x.com", wr.method, url, w.Code, w.Body.String())
		}
	}
}

// TestListMemberWritesRefuseBadUserID checks the member add and remove writes
// answer 400 without a call to x.com when the user id is not numeric.
func TestListMemberWritesRefuseBadUserID(t *testing.T) {
	for _, uid := range []string{"abc", "12a", "-5", "9223372036854775808"} {
		refuseMemberWrite(t, http.MethodDelete, "/v1/lists/40/members/"+uid, "")
		refuseMemberWrite(t, http.MethodPost, "/v1/lists/40/members", fmt.Sprintf(`{"user_id":%q}`, uid))
	}
	refuseMemberWrite(t, http.MethodPost, "/v1/lists/40/members", `{}`)
}

// pathSamples gives every path parameter of v1Routes a value its checks
// accept.
var pathSamples = strings.NewReplacer(
	"{tweetId}", "20", "{listId}", "40", "{communityId}", "40", "{noteId}", "40",
	"{folderId}", "40", "{draftId}", "40", "{scheduledTweetId}", "40", "{callId}", "40",
	"{mediaId}", "40", "{jobId}", "40", "{topicId}", "40", "{trendId}", "40",
	"{userId}", "40", "{woeid}", "1", "{spaceId}", "1abc", "{broadcastId}", "1abc",
	"{conversationId}", "12-13", "{handle}", "alice", "{alias}", "calm-blue-heron",
	"{lang}", "de", "{sort}", "likes", "{category}", "news", "{topic}", "News",
	"{tag}", "go", "{provider}", "google", "{lat}", "1", "{long}", "1",
	"{slug}", "news", "{feedId}", "40",
)

// emptyPathID matches the answer to an empty path value: numericID and
// translationID name the camelCase path parameter, and xapi's id checks say
// `must be numeric, got ""`. Body fields are snake_case, so a refusal of the
// empty {} body (user_id, tweet_id) does not match.
var emptyPathID = regexp.MustCompile(`"message":"[A-Za-z]+ must be a numeric id; \\"\\" is not one"|must be numeric, got \\"\\"`)

// TestRoutesReadTheirPathIDs checks every route reads the path values it
// declares: with a valid value in each one, no id check answers that a value
// is empty. A handler or numericID that reads a name its route does not
// declare gets "" and refuses it.
func TestRoutesReadTheirPathIDs(t *testing.T) {
	for _, rt := range (&Server{}).v1Routes() {
		url := pathSamples.Replace(rt.Path)
		if strings.Contains(url, "{") {
			t.Errorf("%s %s: no sample value for a path parameter", rt.Method, rt.Path)
			continue
		}
		rec := &opRecorder{t: t, body: `{"data":{}}`, anyRequest: true}
		s := writeIDServer(t, rec)
		body := sendWrite(t, s, rt.Method, url, `{}`).Body.String()
		if emptyPathID.MatchString(body) {
			t.Errorf("%s %s: %s", rt.Method, url, body)
		}
	}
}

// refuseMemberWrite sends one member write to a fresh server and expects it
// refused.
func refuseMemberWrite(t *testing.T, method, url, body string) {
	t.Helper()
	rec := &opRecorder{t: t, body: `{"data":{}}`}
	s := writeIDServer(t, rec)
	expectRefused(t, s, rec, sendWrite(t, s, method, url, body), method+" "+url+" "+body)
}
