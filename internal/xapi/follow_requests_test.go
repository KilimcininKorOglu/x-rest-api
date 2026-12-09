package xapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// usersReply is a UsersByRestIds reply for the synthetic users 10 and 20.
const usersReply = `{"data":{"users":[
	{"result":{"__typename":"User","rest_id":"10","legacy":{"screen_name":"alice","name":"Alice"}}},
	{"result":{"__typename":"User","rest_id":"20","legacy":{"screen_name":"bob","name":"Bob"}}}]}}`

// freqRequest is one request the follow request fake received.
type freqRequest struct {
	method, path string
	query        url.Values
	body         string
}

// freqFake answers a friendships call with status and reply, a GraphQL call
// with usersReply, and records every request.
type freqFake struct {
	tls_client.HttpClient
	status int
	reply  string
	reqs   []freqRequest
}

func (f *freqFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	var b []byte
	if req.Body != nil {
		var err error
		if b, err = io.ReadAll(req.Body); err != nil {
			return nil, err
		}
	}
	f.reqs = append(f.reqs, freqRequest{req.Method, req.URL.Path, req.URL.Query(), string(b)})
	status, body := f.status, f.reply
	if strings.Contains(req.URL.Path, "/graphql/") {
		status, body = http.StatusOK, usersReply
	}
	return &fhttp.Response{StatusCode: status, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func freqClient(f *freqFake) *XClient {
	return NewClientFor(NewSessionWithClient(f, "pinned"), Account{Label: "alice", AuthToken: "token", CT0: "ct0"})
}

// TestFollowRequestActionsPostUserID checks accept, deny and cancel each make
// the web client's call: a POST to friendships/<action>.json whose form body
// names the user, and nothing else.
func TestFollowRequestActionsPostUserID(t *testing.T) {
	cases := []struct {
		path string
		act  func(*XClient, string) error
	}{
		{"/i/api/1.1/friendships/accept.json", (*XClient).AcceptFollowRequest},
		{"/i/api/1.1/friendships/deny.json", (*XClient).DenyFollowRequest},
		{"/i/api/1.1/friendships/cancel.json", (*XClient).CancelFollowRequest},
	}
	for _, c := range cases {
		f := &freqFake{status: http.StatusOK, reply: `{"id_str":"50"}`}
		if err := c.act(freqClient(f), "50"); err != nil {
			t.Fatalf("%s: %v", c.path, err)
		}
		if len(f.reqs) != 1 || f.reqs[0].method != http.MethodPost || f.reqs[0].path != c.path {
			t.Fatalf("%s: requests %+v; want one POST to it", c.path, f.reqs)
		}
		form, err := url.ParseQuery(f.reqs[0].body)
		if err != nil {
			t.Fatalf("%s: body %q: %v", c.path, f.reqs[0].body, err)
		}
		if form.Get("user_id") != "50" {
			t.Errorf("%s: body %q; want user_id=50", c.path, f.reqs[0].body)
		}
	}
}

// TestFollowRequestActionWithoutRequestPassesOn checks x.com's answer for a
// user with no pending request (409 code 49, measured live) comes back as an
// upstream error with that status and code, not as a missing user.
func TestFollowRequestActionWithoutRequestPassesOn(t *testing.T) {
	f := &freqFake{status: http.StatusConflict, reply: `{"errors":[{"code":49,"message":"No follow request found."}]}`}
	err := freqClient(f).AcceptFollowRequest("50")
	var up *UpstreamError
	if !errors.As(err, &up) || up.Status != http.StatusConflict || up.Code != 49 || errors.Is(err, ErrUserNotFound) {
		t.Errorf("error %v; want an upstream 409 code 49 that is not ErrUserNotFound", err)
	}
}

// TestFollowRequestsReadsIDsThenUsers checks a list page asks friendships/
// <direction>.json for string ids with the given cursor (-1 for the first
// page), turns the ids into users with one UsersByRestIds call, and returns
// next_cursor_str, which "0" ends.
func TestFollowRequestsReadsIDsThenUsers(t *testing.T) {
	cases := []struct {
		direction, cursor, sent, next, want string
	}{
		{FollowRequestsIncoming, "", "-1", "1700", "1700"},
		{FollowRequestsOutgoing, "1700", "1700", "0", ""},
	}
	for _, c := range cases {
		f := &freqFake{status: http.StatusOK, reply: `{"ids":["10","20"],"next_cursor_str":"` + c.next + `","previous_cursor_str":"0"}`}
		users, next, err := freqClient(f).FollowRequests(c.direction, c.cursor)
		if err != nil {
			t.Fatalf("%s: %v", c.direction, err)
		}
		if len(f.reqs) != 2 {
			t.Fatalf("%s: requests %+v; want the list then UsersByRestIds", c.direction, f.reqs)
		}
		checkListRequest(t, f.reqs[0], c.direction, c.sent)
		checkUsersRequest(t, f.reqs[1])
		if len(users) != 2 || users[0].ScreenName != "alice" || users[1].ScreenName != "bob" || next != c.want {
			t.Errorf("%s: users %+v next %q; want alice, bob and %q", c.direction, users, next, c.want)
		}
	}
}

// checkListRequest checks one friendships list request.
func checkListRequest(t *testing.T, r freqRequest, direction, cursor string) {
	t.Helper()
	if r.method != http.MethodGet || r.path != "/i/api/1.1/friendships/"+direction+".json" {
		t.Errorf("%s: list request %s %s", direction, r.method, r.path)
	}
	if r.query.Get("stringify_ids") != "true" || r.query.Get("cursor") != cursor || r.query.Get("count") != "100" {
		t.Errorf("%s: list query %v; want stringify_ids=true, cursor=%s, count=100", direction, r.query, cursor)
	}
}

// checkUsersRequest checks the UsersByRestIds request names the listed ids.
func checkUsersRequest(t *testing.T, r freqRequest) {
	t.Helper()
	if !strings.HasSuffix(r.path, "/UsersByRestIds") {
		t.Fatalf("users request %s; want UsersByRestIds", r.path)
	}
	var vars struct {
		UserIDs []string `json:"userIds"`
	}
	raw := r.query.Get("variables")
	if raw == "" {
		raw = string(jsonField(t, r.body, "variables"))
	}
	if err := json.Unmarshal([]byte(raw), &vars); err != nil {
		t.Fatalf("variables %q: %v", raw, err)
	}
	if strings.Join(vars.UserIDs, ",") != "10,20" {
		t.Errorf("userIds %v; want [10 20]", vars.UserIDs)
	}
}

// jsonField returns one field of a JSON request body.
func jsonField(t *testing.T, body, field string) json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("body %q: %v", body, err)
	}
	return m[field]
}

// TestFollowRequestsEmptyPageAsksNoUsers checks a page with no ids returns no
// users without a UsersByRestIds call, which an empty id list would fail.
func TestFollowRequestsEmptyPageAsksNoUsers(t *testing.T) {
	f := &freqFake{status: http.StatusOK, reply: `{"ids":[],"next_cursor_str":"0"}`}
	users, next, err := freqClient(f).FollowRequests(FollowRequestsIncoming, "")
	if err != nil || len(users) != 0 || next != "" || len(f.reqs) != 1 {
		t.Errorf("users %v next %q err %v after %d requests; want none, \"\", nil after 1", users, next, err, len(f.reqs))
	}
}

// TestFollowRequestsRefusesBadInput checks a cursor that is not an integer, or
// an unknown list, is ErrBadInput before any request: the cursor goes into
// x.com's query string.
func TestFollowRequestsRefusesBadInput(t *testing.T) {
	cases := []struct{ direction, cursor string }{
		{FollowRequestsIncoming, "abc"},
		{FollowRequestsIncoming, "1&count=1"},
		{FollowRequestsOutgoing, "12345678901234567890"},
		{"pending", ""},
	}
	for _, c := range cases {
		f := &freqFake{status: http.StatusOK, reply: `{"ids":[]}`}
		if _, _, err := freqClient(f).FollowRequests(c.direction, c.cursor); !errors.Is(err, ErrBadInput) || len(f.reqs) != 0 {
			t.Errorf("%s %q: error %v after %d requests; want ErrBadInput and none", c.direction, c.cursor, err, len(f.reqs))
		}
	}
}
