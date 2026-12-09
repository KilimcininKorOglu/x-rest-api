package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// followRequestWrites are the three follow request write routes.
var followRequestWrites = []struct{ method, url string }{
	{http.MethodPut, "/v1/me/follow-requests/incoming/50"},
	{http.MethodDelete, "/v1/me/follow-requests/incoming/50"},
	{http.MethodDelete, "/v1/me/follow-requests/outgoing/50"},
}

// TestFollowRequestWithoutRequestIs409 checks x.com's answer for a user with
// no pending request (409 code 49, measured live on accept, deny and cancel)
// reaches the caller as 409 with x.com's message, and leaves the account
// enabled and unlocked: the account did nothing wrong.
func TestFollowRequestWithoutRequestIs409(t *testing.T) {
	const reply = `{"errors":[{"code":49,"message":"No follow request pending for that user."}]}`
	for _, c := range followRequestWrites {
		label := c.method + " " + c.url
		fake := &statusFake{status: http.StatusConflict, body: reply}
		s := statusServer(t, fake)
		w := sendWrite(t, s, c.method, c.url, "")
		if w.Code != http.StatusConflict || fake.calls != 1 || !strings.Contains(w.Body.String(), "No follow request pending") {
			t.Errorf("%s: status %d after %d calls, body %s; want 409 with x.com's message after 1", label, w.Code, fake.calls, w.Body.String())
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, label)
	}
}

// TestFollowRequestWritesAnswerTheDocumentedStatus checks a done follow
// request write answers the status its OpenAPI row documents, 200, as the
// other user actions do.
func TestFollowRequestWritesAnswerTheDocumentedStatus(t *testing.T) {
	paths := []string{"/v1/me/follow-requests/incoming/{handle}", "/v1/me/follow-requests/incoming/{handle}", "/v1/me/follow-requests/outgoing/{handle}"}
	for i, c := range followRequestWrites {
		fake := &statusFake{status: http.StatusOK, body: `{"id_str":"50"}`}
		s := statusServer(t, fake)
		want := documentedStatus(t, s, c.method, paths[i])
		if w := sendWrite(t, s, c.method, c.url, ""); want != http.StatusOK || w.Code != want || fake.calls != 1 {
			t.Errorf("%s %s: documented %d, served %d after %d calls; want 200 for both after 1", c.method, c.url, want, w.Code, fake.calls)
		}
	}
}

// TestFollowRequestWritesNeedWriteKey checks a key without write permission
// cannot accept, deny or cancel a follow request: 403, no call to x.com, and
// the account left as it was.
func TestFollowRequestWritesNeedWriteKey(t *testing.T) {
	for _, c := range followRequestWrites {
		fake := &statusFake{status: http.StatusOK, body: `{"id_str":"50"}`}
		s := statusServer(t, fake)
		if w := sendReadOnlyMethod(s, c.method, c.url, ""); w.Code != http.StatusForbidden || fake.calls != 0 {
			t.Errorf("%s %s: status %d after %d calls; want 403 and no x.com call", c.method, c.url, w.Code, fake.calls)
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, c.url)
	}
}

// TestFollowRequestListsNeedAnAccount checks both pending lists refuse a
// request that names no account: the list belongs to one account, so a
// rotated pool would answer with whichever account came next.
func TestFollowRequestListsNeedAnAccount(t *testing.T) {
	st := openPoolStore(t)
	s := &Server{store: st, pool: NewPool(st)}
	for _, direction := range []string{"incoming", "outgoing"} {
		w := httptest.NewRecorder()
		s.followRequests(direction)(w, httptest.NewRequest(http.MethodGet, "/v1/me/follow-requests/"+direction, nil))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "needs a specific account") {
			t.Errorf("%s: status %d body %s, want 400 needing an account", direction, w.Code, w.Body.String())
		}
	}
}

// TestFollowRequestListsRefuseBadCursor checks an X-Cursor that is not an
// integer is a 400 before any call to x.com, with the account untouched.
func TestFollowRequestListsRefuseBadCursor(t *testing.T) {
	cases := map[string]string{"/v1/me/follow-requests/incoming": "abc", "/v1/me/follow-requests/outgoing": "1&count=1"}
	for url, cursor := range cases {
		fake := &statusFake{status: http.StatusOK, body: `{"ids":[]}`}
		s := statusServer(t, fake)
		if w := sendReadOnlyMethod(s, http.MethodGet, url, "", "X-Cursor", cursor); w.Code != http.StatusBadRequest || fake.calls != 0 {
			t.Errorf("%s (X-Cursor %q): status %d after %d calls, body %s; want 400 and no x.com call", url, cursor, w.Code, fake.calls, w.Body.String())
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, url)
	}
}

// pathFake answers every request with body and records each path.
type pathFake struct {
	tls_client.HttpClient
	body  string
	paths []string
}

func (f *pathFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	f.paths = append(f.paths, req.URL.Path)
	return &fhttp.Response{StatusCode: http.StatusOK, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

// TestFollowRequestListServesUsers checks each list route reads its own x.com
// list, and that an empty page, whose x.com cursor "0" marks the end, answers
// 200 with an empty data list and no next_cursor.
func TestFollowRequestListServesUsers(t *testing.T) {
	for _, direction := range []string{"incoming", "outgoing"} {
		fake := &pathFake{body: `{"ids":[],"next_cursor_str":"0"}`}
		s := statusServer(t, fake)
		w := sendReadOnlyMethod(s, http.MethodGet, "/v1/me/follow-requests/"+direction, "")
		var reply map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatalf("%s: body %s: %v", direction, w.Body.String(), err)
		}
		_, hasCursor := reply["next_cursor"]
		if w.Code != http.StatusOK || string(reply["data"]) != "[]" || hasCursor {
			t.Errorf("%s: status %d, body %s; want 200 with data [] and no next_cursor", direction, w.Code, w.Body.String())
		}
		if want := "/i/api/1.1/friendships/" + direction + ".json"; len(fake.paths) != 1 || fake.paths[0] != want {
			t.Errorf("%s: x.com paths %v; want only %s", direction, fake.paths, want)
		}
	}
}
