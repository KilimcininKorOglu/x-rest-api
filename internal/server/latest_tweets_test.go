package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// userTweetsLimit is the measured UserTweets limit of one account in 15 minutes.
const userTweetsLimit = 50

// latestFake is x.com for POST /v1/users/latest-tweets. A UserTweets request
// answers one tweet whose id is the user's id with a 9 in front, or no tweet
// for a user in empty, and uses up one of the account's requests; an account
// with none left gets 429, and one in daily gets 429 code 88 with requests left. A
// UsersByScreenNames request knows the handles in known and answers an empty
// entry for any other.
type latestFake struct {
	tls_client.HttpClient
	t       *testing.T
	left    map[string]int    // UserTweets requests left per auth_token
	daily   map[string]bool   // auth_tokens at x.com's hidden 24-hour limit
	known   map[string]string // user id per lower-case handle
	empty   map[string]bool   // user ids without a tweet
	reads   []string          // user id of every UserTweets request
	tokens  []string          // auth_token of every UserTweets request
	lookups [][]string        // screen_names of every UsersByScreenNames request
	onRead  func()            // runs on every UserTweets request
}

func (f *latestFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	vars, err := requestVars(req)
	if err != nil {
		f.t.Fatalf("variables of %s: %v", req.URL, err)
	}
	switch op := path.Base(req.URL.Path); op {
	case "UserTweets":
		return f.userTweets(tokensOf([]string{strings.Join(req.Header["cookie"], "; ")})[0], fmt.Sprint(vars["userId"])), nil
	case "UsersByScreenNames":
		return f.usersByScreenNames(vars["screen_names"]), nil
	default:
		f.t.Errorf("unexpected request to %s", op)
		return latestReply(http.StatusNotFound, fhttp.Header{}, `{}`), nil
	}
}

func latestReply(status int, h fhttp.Header, body string) *fhttp.Response {
	return &fhttp.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func (f *latestFake) userTweets(token, id string) *fhttp.Response {
	f.reads, f.tokens = append(f.reads, id), append(f.tokens, token)
	if f.onRead != nil {
		f.onRead()
	}
	h := fhttp.Header{}
	h.Set("x-rate-limit-limit", strconv.Itoa(userTweetsLimit))
	h.Set("x-rate-limit-reset", strconv.FormatInt(time.Now().Add(10*time.Minute).Unix(), 10))
	if f.daily[token] {
		h.Set("x-rate-limit-remaining", "40")
		return latestReply(http.StatusTooManyRequests, h, `{"errors":[{"code":88,"message":"Rate limit exceeded."}]}`)
	}
	if f.left[token] == 0 {
		h.Set("x-rate-limit-remaining", "0")
		return latestReply(http.StatusTooManyRequests, h, "Rate limit exceeded\n")
	}
	f.left[token]--
	h.Set("x-rate-limit-remaining", strconv.Itoa(f.left[token]))
	entry := ""
	if !f.empty[id] {
		entry = `{"entryId":"tweet-9` + id + `","content":{"entryType":"TimelineTimelineItem","itemContent":{"itemType":"TimelineTweet",` +
			`"tweet_results":{"result":{"__typename":"Tweet","rest_id":"9` + id + `",` +
			`"core":{"user_results":{"result":{"__typename":"User","rest_id":"` + id + `","core":{"screen_name":"example_user","name":"Example"},"legacy":{}}}},` +
			`"legacy":{"full_text":"Example post"}}}}}}`
	}
	return latestReply(http.StatusOK, h, `{"data":{"user":{"result":{"timeline":{"timeline":{"instructions":[`+
		`{"type":"TimelineAddEntries","entries":[`+entry+`]}]}}}}}}`)
}

func (f *latestFake) usersByScreenNames(names any) *fhttp.Response {
	list, ok := names.([]any)
	if !ok {
		f.t.Fatalf("screen_names is %T, want a list", names)
	}
	var sent, users []string
	for _, n := range list {
		name := fmt.Sprint(n)
		sent = append(sent, name)
		user := `{}`
		if id := f.known[strings.ToLower(name)]; id != "" {
			user = `{"result":{"__typename":"User","rest_id":"` + id + `","core":{"screen_name":"` + name + `","name":"Example"}}}`
		}
		users = append(users, user)
	}
	f.lookups = append(f.lookups, sent)
	return latestReply(http.StatusOK, fhttp.Header{}, `{"data":{"users":[`+strings.Join(users, ",")+`]}}`)
}

// latestServer returns a server whose x.com is f, with the account alice
// (auth_token "token") and one account per label in more (auth_token
// "token-<label>").
func latestServer(t *testing.T, f *latestFake, more ...string) *Server {
	t.Helper()
	f.t = t
	s := rawServer(t, &opRecorder{t: t})
	for _, label := range more {
		if _, err := s.store.CreateAccount(label, "token-"+label, "ct0", true); err != nil {
			t.Fatalf("create account %s: %v", label, err)
		}
	}
	s.sess = xapi.NewSessionWithClient(f, "pinned")
	return s
}

// latestAnswer is a reply of the route.
type latestAnswer struct {
	*httptest.ResponseRecorder
	info *reqInfo // what the request log stores
	Data []struct {
		RestID string `json:"rest_id"`
	} `json:"data"`
	Unread []string `json:"unread_users"`
}

// sendLatest posts body to the route on ctx and decodes a JSON reply.
func sendLatest(t *testing.T, ctx context.Context, s *Server, body string, hdr ...string) latestAnswer {
	t.Helper()
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Path == "/v1/users/latest-tweets" {
			router.Method(rt.Method, rt.Path, rt.Handler)
		}
	}
	req, ri := withReqInfo(bodyReq(http.MethodPost, "/v1/users/latest-tweets", body, hdr...).WithContext(ctx))
	a := latestAnswer{ResponseRecorder: httptest.NewRecorder(), info: ri}
	router.ServeHTTP(a.ResponseRecorder, req)
	if strings.HasPrefix(a.Header().Get("content-type"), "application/json") {
		if err := json.Unmarshal(a.Body.Bytes(), &a); err != nil {
			t.Fatalf("decode %s: %v", a.Body, err)
		}
	}
	return a
}

// read returns the ids of the users whose tweet the reply holds.
func (a latestAnswer) read() []string {
	out := []string{}
	for _, tw := range a.Data {
		out = append(out, strings.TrimPrefix(tw.RestID, "9"))
	}
	return out
}

// expectUnread checks the reply is a 200 that names want, in this order, as the
// unread users in the header and in the JSON body, and that the request log
// keeps the reason without counting the request as failed.
func (a latestAnswer) expectUnread(t *testing.T, want ...string) {
	t.Helper()
	if a.Code != http.StatusOK || !slices.Equal(a.Unread, want) || a.Header().Get("X-Unread-Users") != strings.Join(want, ",") {
		t.Errorf("status %d, unread_users %v, X-Unread-Users %q; want 200 and %v in both (body %s)",
			a.Code, a.Unread, a.Header().Get("X-Unread-Users"), want, a.Body)
	}
	if a.info.errMsg == "" || a.info.upstreamStatus != nil {
		t.Errorf("logged error %q, upstream status %v; want a reason and no upstream status", a.info.errMsg, a.info.upstreamStatus)
	}
}

// userIDs returns n user ids and the request body that names them.
func userIDs(t *testing.T, n int) ([]string, string) {
	t.Helper()
	ids := make([]string, n)
	for i := range ids {
		ids[i] = strconv.Itoa(1001 + i)
	}
	body, err := json.Marshal(map[string]any{"ids": ids})
	if err != nil {
		t.Fatalf("marshal ids: %v", err)
	}
	return ids, string(body)
}

// TestLatestTweetsGoesOnWithTheNextAccount checks 80 users are read with two
// accounts of 50 requests each: no user is asked for twice, the tweets come in
// the order of the request, and each account keeps its 10 percent reserve.
func TestLatestTweetsGoesOnWithTheNextAccount(t *testing.T) {
	f := &latestFake{left: map[string]int{"token": userTweetsLimit, "token-bob": userTweetsLimit}}
	ids, body := userIDs(t, 80)
	a := sendLatest(t, t.Context(), latestServer(t, f, "bob"), body)

	if a.Code != http.StatusOK || !slices.Equal(a.read(), ids) {
		t.Errorf("status %d, read %v; want 200 and all 80 users in order", a.Code, a.read())
	}
	if !slices.Equal(f.reads, ids) {
		t.Errorf("x.com was asked for %v; want each user once", f.reads)
	}
	if strings.Contains(a.Body.String(), "unread_users") || a.Header().Values("X-Unread-Users") != nil {
		t.Errorf("a complete reply names unread users: header %v", a.Header())
	}
	for token, left := range f.left {
		if left < 5 {
			t.Errorf("account %s has %d requests left, want its reserve of 5", token, left)
		}
	}
}

// TestLatestTweetsNamesTheUsersItCouldNotRead checks a server with one account
// answers 60 users with what it read before the reserve and names every other
// user, so the caller can ask for those alone. CSV carries them in the header.
func TestLatestTweetsNamesTheUsersItCouldNotRead(t *testing.T) {
	ids, body := userIDs(t, 60)
	for _, media := range []string{mediaJSON, mediaCSV} {
		f := &latestFake{left: map[string]int{"token": userTweetsLimit}}
		a := sendLatest(t, t.Context(), latestServer(t, f), body, "Accept", media)
		unread := strings.Split(a.Header().Get("X-Unread-Users"), ",")
		if a.Code != http.StatusOK || len(f.reads) != 45 {
			t.Fatalf("%s: status %d after %d reads; want 200 after 45 (body %s)", media, a.Code, len(f.reads), a.Body)
		}
		if got := slices.Sorted(slices.Values(slices.Concat(f.reads, unread))); !slices.Equal(got, ids) {
			t.Errorf("%s: read and unread users are %v; want each of the 60 once", media, got)
		}
		if media == mediaJSON && (!slices.Equal(a.Unread, unread) || !slices.Equal(a.read(), f.reads)) {
			t.Errorf("JSON names %v unread and holds %v; want %v and %v", a.Unread, a.read(), unread, f.reads)
		}
		if media == mediaCSV && strings.Count(a.Body.String(), "\n") != 46 {
			t.Errorf("CSV has %d lines; want a header and 45 tweets", strings.Count(a.Body.String(), "\n"))
		}
	}
}

// TestLatestTweetsPinnedStopsAtTheFirstFailure checks a request that names its
// account stops at x.com's first 429, asks no other account, and puts the user
// that failed last, so a repeat does not start with it again.
func TestLatestTweetsPinnedStopsAtTheFirstFailure(t *testing.T) {
	f := &latestFake{left: map[string]int{"token": 3, "token-bob": userTweetsLimit}}
	_, body := userIDs(t, 6)
	a := sendLatest(t, t.Context(), latestServer(t, f, "bob"), body, "X-Account", "alice")

	a.expectUnread(t, "1005", "1006", "1004")
	if got := a.read(); !slices.Equal(got, []string{"1001", "1002", "1003"}) {
		t.Errorf("read %v, want the first three users", got)
	}
	if !slices.Equal(f.tokens, []string{"token", "token", "token", "token"}) {
		t.Errorf("requests went out as %v; want four from alice", f.tokens)
	}
}

// TestLatestTweetsAnswersAnErrorWhenNothingWasRead checks a request that got
// nowhere is an error, not an empty 200, and that a batch x.com refuses on
// every account costs at most the 3 requests of any read.
func TestLatestTweetsAnswersAnErrorWhenNothingWasRead(t *testing.T) {
	cases := []struct {
		name, account string
		more          []string
		status, reads int
	}{
		{"pinned", "alice", nil, http.StatusTooManyRequests, 1},
		{"one account", "", nil, http.StatusServiceUnavailable, 1},
		{"four accounts", "", []string{"bob", "carol", "dave"}, http.StatusTooManyRequests, 3},
	}
	for _, c := range cases {
		f := &latestFake{left: map[string]int{}}
		_, body := userIDs(t, 5)
		a := sendLatest(t, t.Context(), latestServer(t, f, c.more...), body, "X-Account", c.account)
		if a.Code != c.status || len(f.reads) != c.reads || a.Header().Values("X-Unread-Users") != nil {
			t.Errorf("%s: status %d after %d requests, header %v; want %d after %d and no unread users",
				c.name, a.Code, len(f.reads), a.Header(), c.status, c.reads)
		}
	}
}

// TestLatestTweetsKeepsSettledUsersOutOfUnread checks users x.com has no tweet
// for count as read: a later failure is still a 200 that names only the rest.
func TestLatestTweetsKeepsSettledUsersOutOfUnread(t *testing.T) {
	f := &latestFake{left: map[string]int{"token": 2}, empty: map[string]bool{"1001": true, "1002": true}}
	_, body := userIDs(t, 4)
	a := sendLatest(t, t.Context(), latestServer(t, f), body, "X-Account", "alice")

	a.expectUnread(t, "1004", "1003")
	if len(a.Data) != 0 || !strings.Contains(a.Body.String(), `"data":[]`) {
		t.Errorf("body %s; want an empty list", a.Body)
	}
}

// TestLatestTweetsResolvesHandlesInOneRequest checks ids, handles and profile
// URLs are told apart by their form in either field, all handles go out in one
// UsersByScreenNames request, and a handle x.com does not know is skipped. A
// hostile handle never comes back in the reply's header or list.
func TestLatestTweetsResolvesHandlesInOneRequest(t *testing.T) {
	const body = `{"ids":["1001","alice"],"handles":["x.com/i/user/1002","@Bob","ghost","a,b\r\nX-Evil: 1","kötü"]}`
	known := map[string]string{"alice": "2001", "bob": "2002"}

	f := &latestFake{left: map[string]int{"token": userTweetsLimit}, known: known}
	a := sendLatest(t, t.Context(), latestServer(t, f), body)
	if a.Code != http.StatusOK || !slices.Equal(a.read(), []string{"1001", "1002", "2001", "2002"}) {
		t.Errorf("status %d, read %v; want 200 and ids 1001, 1002, 2001, 2002 (body %s)", a.Code, a.read(), a.Body)
	}
	if len(f.lookups) != 1 || !slices.Equal(f.lookups[0][:3], []string{"alice", "Bob", "ghost"}) {
		t.Errorf("handle lookups %q; want one for all handles", f.lookups)
	}

	f = &latestFake{left: map[string]int{"token": 1}, known: known}
	a = sendLatest(t, t.Context(), latestServer(t, f), body, "X-Account", "alice")
	a.expectUnread(t, "alice", "Bob", "1002")
}

// TestLatestTweetsRefusesAnIDXCannotParse checks a digit string past int64 is a
// 400 before x.com is asked, as on the other lookups, and leaves the account
// unlocked.
func TestLatestTweetsRefusesAnIDXCannotParse(t *testing.T) {
	f := &latestFake{left: map[string]int{"token": userTweetsLimit}}
	s := latestServer(t, f)
	a := sendLatest(t, t.Context(), s, `{"ids":["1001","99999999999999999999"]}`)
	if a.Code != http.StatusBadRequest || len(f.reads) != 0 {
		t.Errorf("status %d after %d reads; want 400 and none", a.Code, len(f.reads))
	}
	assertNoLocks(t, s, "id past int64")
}

// TestLatestTweetsStopsWhenTheCallerLeaves checks a closed connection ends the
// batch: the users left are not read for nobody.
func TestLatestTweetsStopsWhenTheCallerLeaves(t *testing.T) {
	ctx, leave := context.WithCancel(t.Context())
	f := &latestFake{left: map[string]int{"token": userTweetsLimit}}
	f.onRead = func() {
		if len(f.reads) == 2 {
			leave()
		}
	}
	_, body := userIDs(t, 5)
	sendLatest(t, ctx, latestServer(t, f), body)
	if len(f.reads) != 2 {
		t.Errorf("x.com was asked for %v; want no request after the caller left", f.reads)
	}
}

// TestUnreadUsersAreDocumentedOnLatestTweetsOnly checks the API document gives
// the X-Unread-Users header and the unread_users field to the one route that
// answers them.
func TestUnreadUsersAreDocumentedOnLatestTweetsOnly(t *testing.T) {
	s := &Server{}
	if err := s.buildSpec(s.v1Routes()); err != nil {
		t.Fatalf("buildSpec: %v", err)
	}
	type success struct {
		Headers map[string]any `json:"headers"`
		Content map[string]struct {
			Schema struct {
				Properties map[string]any `json:"properties"`
			} `json:"schema"`
		} `json:"content"`
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Responses map[string]success `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(s.spec, &doc); err != nil {
		t.Fatalf("decode spec: %v", err)
	}
	for p, methods := range doc.Paths {
		want := p == "/v1/users/latest-tweets"
		for method, op := range methods {
			ok := op.Responses["200"]
			header := ok.Headers["X-Unread-Users"] != nil
			field := ok.Content[mediaJSON].Schema.Properties["unread_users"] != nil
			if header != want || field != want {
				t.Errorf("%s %s: header %v, field %v; want %v", method, p, header, field, want)
			}
		}
	}
}
