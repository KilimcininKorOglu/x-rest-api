package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// synPageClient stands in for syndication.twitter.com: it answers every request
// with status and body and counts the requests.
type synPageClient struct {
	tls_client.HttpClient
	status int
	body   string
	reset  string // x-rate-limit-reset of the reply; empty sends none
	calls  int
}

func (c *synPageClient) Do(*fhttp.Request) (*fhttp.Response, error) {
	c.calls++
	h := fhttp.Header{}
	if c.reset != "" {
		h.Set("x-rate-limit-reset", c.reset)
	}
	return &fhttp.Response{StatusCode: c.status, Header: h, Body: io.NopCloser(strings.NewReader(c.body))}, nil
}

// synAlicePage is a profile page with one tweet by alice, in the shape the live
// page sends.
const synAlicePage = `<html><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{` +
	`"headerProps":{"screenName":"alice"},"timeline":{"entries":[{"type":"tweet","content":{"tweet":{` +
	`"id_str":"11","full_text":"hello","user":{"id_str":"1","screen_name":"alice","name":"Alice"}}}}]}}}}</script></html>`

// synUnknownPage is the page x.com serves with 200 for a handle it has no
// profile page for (measured): no headerProps and no entries.
const synUnknownPage = `<html><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{` +
	`"lang":"en","timeline":{"entries":[]}}}}</script></html>`

// synServe sends GET url to the syndication route of a server whose only
// account is alice and whose syndication host is c.
func synServe(t *testing.T, c *synPageClient, url string) (*httptest.ResponseRecorder, *Server) {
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
	s := NewServer(st, xapi.NewSessionWithClient(c, "pinned"))
	r := chi.NewRouter()
	r.Get("/v1/users/{handle}/tweets/syndication", s.syndicationProfile)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
	return w, s
}

// checkAccountUntouched checks the route left the account pool alone: the
// route uses no account, so no answer of x.com may lock or disable one.
func checkAccountUntouched(t *testing.T, s *Server) {
	t.Helper()
	a, err := s.store.GetAccountByLabel("alice")
	if err != nil {
		t.Fatalf("get account: %v", err)
	}
	locks, err := s.store.ActiveLocksByAccount()
	if err != nil {
		t.Fatalf("locks: %v", err)
	}
	if !a.Enabled || len(locks) != 0 {
		t.Errorf("account enabled %v, locks %v; want enabled and no lock", a.Enabled, locks)
	}
}

// TestSyndicationRouteServesPageTweets checks the route answers the page's
// tweets as a list with no next_cursor, because the page has one page only.
func TestSyndicationRouteServesPageTweets(t *testing.T) {
	c := &synPageClient{status: 200, body: synAlicePage}
	w, s := synServe(t, c, "/v1/users/alice/tweets/syndication")
	if w.Code != http.StatusOK {
		t.Fatalf("status %d body %s; want 200", w.Code, w.Body)
	}
	var got struct {
		Data []struct {
			RestID string `json:"rest_id"`
			Text   string `json:"text"`
		} `json:"data"`
		NextCursor string `json:"next_cursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", w.Body, err)
	}
	if len(got.Data) != 1 || got.Data[0].RestID != "11" || got.Data[0].Text != "hello" || got.NextCursor != "" {
		t.Errorf("reply %s; want tweet 11 with text hello and no next_cursor", w.Body)
	}
	checkAccountUntouched(t, s)
}

// TestSyndicationRouteErrors checks each failure keeps its meaning for the
// caller and leaves the accounts alone: x.com's refusal stays 429, a handle
// x.com has no page for is 404, and a value that is not a handle is 400
// without a request to x.com.
func TestSyndicationRouteErrors(t *testing.T) {
	cases := []struct {
		name, url string
		status    int
		body      string
		want      int
		calls     int
	}{
		{"refused", "/v1/users/alice/tweets/syndication", 429, "Rate limit exceeded\n", http.StatusTooManyRequests, 1},
		{"unknown", "/v1/users/nobody/tweets/syndication", 200, synUnknownPage, http.StatusNotFound, 1},
		{"not a handle", "/v1/users/a.b/tweets/syndication", 200, synAlicePage, http.StatusBadRequest, 0},
		{"too long", "/v1/users/abcdefghijklmnop/tweets/syndication", 200, synAlicePage, http.StatusBadRequest, 0},
	}
	for _, tc := range cases {
		c := &synPageClient{status: tc.status, body: tc.body}
		w, s := synServe(t, c, tc.url)
		if w.Code != tc.want || c.calls != tc.calls {
			t.Errorf("%s: status %d after %d requests to x.com; want %d after %d", tc.name, w.Code, c.calls, tc.want, tc.calls)
		}
		checkAccountUntouched(t, s)
	}
}

// TestSyndicationRouteTellsWhenToRetry checks a refusal carries Retry-After in
// seconds up to x.com's reset time, so a caller knows when the page can be
// read again.
func TestSyndicationRouteTellsWhenToRetry(t *testing.T) {
	reset := time.Now().Add(10 * time.Minute)
	c := &synPageClient{status: 429, body: "Rate limit exceeded\n", reset: strconv.FormatInt(reset.Unix(), 10)}
	w, s := synServe(t, c, "/v1/users/alice/tweets/syndication")
	secs, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if w.Code != http.StatusTooManyRequests || err != nil || secs < 540 || secs > 600 {
		t.Errorf("status %d Retry-After %q; want 429 with about 600 seconds", w.Code, w.Header().Get("Retry-After"))
	}
	checkAccountUntouched(t, s)
}
