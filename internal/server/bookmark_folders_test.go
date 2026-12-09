package server

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
)

// folderReplies answers each folder op the way the web client expects a
// success: the folder object for create and edit, "Done" for the rest.
var folderReplies = map[string]string{
	"createBookmarkFolder":          `{"data":{"bookmark_collection_create":{"id":"40","name":"Reading"}}}`,
	"EditBookmarkFolder":            `{"data":{"bookmark_collection_update":{"id":"40","name":"Reading"}}}`,
	"DeleteBookmarkFolder":          `{"data":{"bookmark_collection_delete":"Done"}}`,
	"bookmarkTweetToFolder":         `{"data":{"bookmark_collection_tweet_put":"Done"}}`,
	"RemoveTweetFromBookmarkFolder": `{"data":{"bookmark_collection_tweet_delete":"Done"}}`,
}

// folderCase is one folder write with the op and variables the web client
// sends for it, and the status the route answers.
type folderCase struct {
	method, url, body string
	op                string
	vars              map[string]any
	status            int
}

var folderCases = []folderCase{
	{http.MethodPost, "/v1/me/bookmarks/folders", `{"name":"  Reading "}`, "createBookmarkFolder",
		map[string]any{"name": "Reading"}, http.StatusCreated},
	{http.MethodPatch, "/v1/me/bookmarks/folders/40", `{"name":"Reading\n"}`, "EditBookmarkFolder",
		map[string]any{"bookmark_collection_id": "40", "name": "Reading"}, http.StatusOK},
	{http.MethodDelete, "/v1/me/bookmarks/folders/40", "", "DeleteBookmarkFolder",
		map[string]any{"bookmark_collection_id": "40"}, http.StatusOK},
	{http.MethodPost, "/v1/me/bookmarks/folders/40/tweets/20", "", "bookmarkTweetToFolder",
		map[string]any{"bookmark_collection_id": "40", "tweet_id": "20"}, http.StatusOK},
	{http.MethodDelete, "/v1/me/bookmarks/folders/40/tweets/20", "", "RemoveTweetFromBookmarkFolder",
		map[string]any{"bookmark_collection_id": "40", "tweet_id": "20"}, http.StatusOK},
}

// TestFolderWritesSendTheWebClientVariables checks each folder route sends
// the op and variables of the web client (the name trimmed, as its create
// modal does) and answers with the documented status.
func TestFolderWritesSendTheWebClientVariables(t *testing.T) {
	for _, fc := range folderCases {
		rec := &opRecorder{t: t, byOp: folderReplies}
		s := writeIDServer(t, rec)
		w := sendWrite(t, s, fc.method, fc.url, fc.body)
		label := fc.method + " " + fc.url
		if w.Code != fc.status {
			t.Errorf("%s: status %d body %s, want %d", label, w.Code, w.Body.String(), fc.status)
		}
		if len(rec.ops) != 1 || rec.ops[0] != fc.op || !maps.Equal(stringVars(rec.vars[0]), stringVars(fc.vars)) {
			t.Errorf("%s: ops %v vars %v, want %s %v", label, rec.ops, rec.vars, fc.op, fc.vars)
		}
	}
}

// stringVars keeps the string values of vars, so maps.Equal can compare them.
func stringVars(vars map[string]any) map[string]string {
	out := map[string]string{}
	for k, v := range vars {
		if s, ok := v.(string); ok {
			out[k] = s
		}
	}
	return out
}

// TestCreateFolderReturnsTheFolder checks the create route answers with the
// folder x.com made.
func TestCreateFolderReturnsTheFolder(t *testing.T) {
	rec := &opRecorder{t: t, byOp: folderReplies}
	s := writeIDServer(t, rec)
	w := sendWrite(t, s, http.MethodPost, "/v1/me/bookmarks/folders", `{"name":"Reading"}`)
	var got struct {
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	if want := map[string]string{"id": "40", "name": "Reading"}; !maps.Equal(got.Data, want) {
		t.Errorf("data %v, want %v", got.Data, want)
	}
}

// badFolderNames are names the web client's folder inputs refuse.
var badFolderNames = []string{
	`{}`, `{"name":""}`, `{"name":"  \t\n"}`, `{"name":"` + strings.Repeat("a", 26) + `"}`,
	`{"name":"` + strings.Repeat("😀", 13) + `"}`, `{"name":12}`, `not json`,
}

// TestFolderWritesRefuseBadName checks create and rename answer 400 without a
// call to x.com for a name the web client refuses.
func TestFolderWritesRefuseBadName(t *testing.T) {
	for _, url := range []string{"/v1/me/bookmarks/folders", "/v1/me/bookmarks/folders/40"} {
		method := http.MethodPost
		if url != "/v1/me/bookmarks/folders" {
			method = http.MethodPatch
		}
		for _, body := range badFolderNames {
			rec := &opRecorder{t: t, byOp: folderReplies}
			s := writeIDServer(t, rec)
			expectRefused(t, s, rec, sendWrite(t, s, method, url, body), method+" "+url+" "+body)
		}
	}
}

// TestCreateFolderChecksNameBeforeKey checks a read-only key gets 400 for a
// bad name and 403 for a good one: the name is checked before the write gate,
// and neither reaches x.com.
func TestCreateFolderChecksNameBeforeKey(t *testing.T) {
	for _, body := range append(badFolderNames, `{"name":"Reading"}`) {
		rec := &opRecorder{t: t, byOp: folderReplies}
		s := writeIDServer(t, rec)
		w := sendReadOnly(s, "/v1/me/bookmarks/folders", body)
		want := http.StatusBadRequest
		if body == `{"name":"Reading"}` {
			want = http.StatusForbidden
		}
		if w.Code != want || len(rec.ops) != 0 {
			t.Errorf("%s: status %d ops %v, want %d and no x.com call", body, w.Code, rec.ops, want)
		}
		assertAccountUntouched(t, s)
	}
}

// TestFolderTweetWritesRefuseBadTweetID checks a tweet id x.com cannot parse
// is refused with 400 before any account is used.
func TestFolderTweetWritesRefuseBadTweetID(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		for _, id := range []string{"abc", "12a", "-5", "9223372036854775808"} {
			rec := &opRecorder{t: t, byOp: folderReplies}
			s := writeIDServer(t, rec)
			url := "/v1/me/bookmarks/folders/40/tweets/" + id
			expectRefused(t, s, rec, sendWrite(t, s, method, url, ""), method+" "+url)
		}
	}
}

// TestFolderWritesCheckIDsBeforeKey checks a read-only key gets 400 for a
// folder or tweet id x.com cannot parse and 403 for numeric ones: the ids are
// checked before the write gate, and none of these calls reaches x.com.
func TestFolderWritesCheckIDsBeforeKey(t *testing.T) {
	cases := map[string]int{
		"/v1/me/bookmarks/folders/abc":           http.StatusBadRequest,
		"/v1/me/bookmarks/folders/abc/tweets/20": http.StatusBadRequest,
		"/v1/me/bookmarks/folders/40/tweets/abc": http.StatusBadRequest,
		"/v1/me/bookmarks/folders/40/tweets/20":  http.StatusForbidden,
	}
	for url, want := range cases {
		if checked := checkReadOnlyMethods(t, url, want); checked != 2 {
			t.Errorf("%s: %d methods routed, want 2", url, checked)
		}
	}
}

// checkReadOnlyMethods sends url with a read-only key under each write method
// the folder routes use, expects want for every routed one, and returns how
// many were routed.
func checkReadOnlyMethods(t *testing.T, url string, want int) int {
	t.Helper()
	checked := 0
	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodDelete} {
		rec := &opRecorder{t: t, byOp: folderReplies}
		s := writeIDServer(t, rec)
		w := sendReadOnlyMethod(s, method, url, `{"name":"Reading"}`)
		if w.Code == http.StatusMethodNotAllowed {
			continue
		}
		checked++
		if w.Code != want || len(rec.ops) != 0 {
			t.Errorf("%s %s: status %d ops %v, want %d and no x.com call", method, url, w.Code, rec.ops, want)
		}
		assertAccountUntouched(t, s)
	}
	return checked
}

// sendReadOnlyMethod is sendReadOnly with a chosen method and extra headers hdr
// given as name, value pairs.
func sendReadOnlyMethod(s *Server, method, url, body string, hdr ...string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		router.Method(rt.Method, rt.Path, rt.Handler)
	}
	req, ri := withReqInfo(httptest.NewRequest(method, url, strings.NewReader(body)))
	ri.apiKey = &store.APIKey{CanWrite: false}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// TestFolderTweetsReadChecksID checks GET /v1/me/bookmarks/folders/{folderId} answers
// 400 without a call to x.com for an id x.com cannot parse, on both branches,
// and lets a numeric id through. x.com answers such an id with a ParseInt error
// and no data (measured live), which the typed read gave as an empty 200.
func TestFolderTweetsReadChecksID(t *testing.T) {
	bad := []string{"abc", "12a", "-5", "%2B12", "9223372036854775808", "99999999999999999999"}
	for _, accept := range []string{mediaJSON, mediaRaw} {
		for _, id := range bad {
			url := "/v1/me/bookmarks/folders/" + id
			rec := &opRecorder{t: t, body: `{"data":{}}`}
			s := writeIDServer(t, rec)
			if w := sendReadOnlyMethod(s, http.MethodGet, url, "", "Accept", accept); w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
				t.Errorf("%s (%s): status %d ops %v; want 400 and no x.com call", url, accept, w.Code, rec.ops)
			}
			assertAccountUntouched(t, s)
		}
		rec := &opRecorder{t: t, body: `{"data":{}}`}
		sendReadOnlyMethod(writeIDServer(t, rec), http.MethodGet, "/v1/me/bookmarks/folders/40", "", "Accept", accept)
		if len(rec.ops) != 1 || rec.ops[0] != "BookmarkFolderTimeline" {
			t.Errorf("/v1/me/bookmarks/folders/40 (%s): ops %v; want one BookmarkFolderTimeline call", accept, rec.ops)
		}
	}
}

// TestFolderWritesFailWithoutResult checks a reply without the result the web
// client checks for is a 502, never a success.
func TestFolderWritesFailWithoutResult(t *testing.T) {
	for _, fc := range folderCases {
		rec := &opRecorder{t: t, body: `{"data":{}}`}
		s := writeIDServer(t, rec)
		if w := sendWrite(t, s, fc.method, fc.url, fc.body); w.Code != http.StatusBadGateway {
			t.Errorf("%s %s: status %d, want 502", fc.method, fc.url, w.Code)
		}
	}
}

// TestFolderWritesAnswerNoFeatureWith403 checks the reply x.com gives an
// account without bookmark folders (code 37, measured live on every folder op)
// is a 403 that leaves the account enabled and unlocked.
func TestFolderWritesAnswerNoFeatureWith403(t *testing.T) {
	body := `{"data":{},"errors":[{"code":37,"extensions":{"code":37,"kind":"Permissions","name":"AuthorizationError"},"kind":"Permissions","message":"Authorization: User is not authorized to use bookmark collections."}]}`
	for _, fc := range folderCases {
		rec := &opRecorder{t: t, body: body}
		s := writeIDServer(t, rec)
		label := fc.method + " " + fc.url
		if w := sendWrite(t, s, fc.method, fc.url, fc.body); w.Code != http.StatusForbidden {
			t.Errorf("%s: status %d, want 403", label, w.Code)
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, label)
	}
}
