package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"

	"x-rest-api/internal/store"
)

// capFake is x.com for reads that run at the same time: it counts the requests
// and answers each one after a moment, so all of them are under way together.
type capFake struct {
	tls_client.HttpClient
	body string
	sent atomic.Int64
}

func (f *capFake) Do(*fhttp.Request) (*fhttp.Response, error) {
	f.sent.Add(1)
	time.Sleep(20 * time.Millisecond)
	return latestReply(http.StatusOK, fhttp.Header{}, f.body), nil
}

const emptyTimeline = `{"data":{"user":{"result":{"timeline":{"timeline":{"instructions":[]}}}}}}`

// capRig is the served router with the account alice, a daily cap and the key
// "k", which may write.
func capRig(t *testing.T, body, limit string) (*Server, *capFake, func(method, target string, kv ...string) *httptest.ResponseRecorder) {
	t.Helper()
	f := &capFake{body: body}
	s := statusServer(t, f)
	if err := s.store.SetSetting(store.SettingDailyRequestLimit, limit); err != nil {
		t.Fatalf("set cap: %v", err)
	}
	if _, err := s.store.CreateAPIKey("k", "k", true, nil); err != nil {
		t.Fatalf("create key: %v", err)
	}
	h, err := s.Routes(http.NotFoundHandler())
	if err != nil {
		t.Fatalf("routes: %v", err)
	}
	return s, f, func(method, target string, kv ...string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, apiReq(method, target, append(kv, "Authorization", "Bearer k")...))
		return w
	}
}

// dailyCount returns the reads counted on alice today.
func dailyCount(t *testing.T, s *Server) int {
	t.Helper()
	a, err := s.store.GetAccountByLabel("alice")
	if err != nil {
		t.Fatalf("get account: %v", err)
	}
	return a.DailyCount
}

// TestDailyCapHoldsForParallelReads checks 20 reads at the same time send no
// more requests than the cap allows, on a rotating and on a pinned read.
func TestDailyCapHoldsForParallelReads(t *testing.T) {
	const limit, reads = 3, 20
	for account, refused := range map[string]int{"": http.StatusServiceUnavailable, "alice": http.StatusTooManyRequests} {
		s, f, send := capRig(t, emptyTimeline, strconv.Itoa(limit))
		statuses := make([]int, reads)
		var wg sync.WaitGroup
		for i := range reads {
			wg.Go(func() { statuses[i] = send("GET", "/v1/users/12/tweets", "X-Account", account).Code })
		}
		wg.Wait()
		slices.Sort(statuses)
		want := append(slices.Repeat([]int{http.StatusOK}, limit), slices.Repeat([]int{refused}, reads-limit)...)
		if sent := f.sent.Load(); sent != limit || !slices.Equal(statuses, want) {
			t.Errorf("X-Account %q: %d requests sent, statuses %v; want %d and %v", account, sent, statuses, limit, want)
		}
		if n := dailyCount(t, s); n != limit {
			t.Errorf("X-Account %q: %d reads counted, want %d", account, n, limit)
		}
	}
}

// TestNamedReadAtTheCapIsRefused checks a read that names its account, or that
// only the account itself can answer, gets the server's own 429 and no public
// data, and that nothing is sent. A write is neither refused nor counted.
func TestNamedReadAtTheCapIsRefused(t *testing.T) {
	s, f, send := capRig(t, `{"data":{"favorite_tweet":"Done"}}`, "1")
	if err := s.store.SetSetting(store.SettingPublicFallback, "true"); err != nil {
		t.Fatalf("set fallback: %v", err)
	}
	capToday(t, s, "alice")
	for _, target := range []string{"/v1/users/example_user", "/v1/me/bookmarks", "/v1/dm/inbox"} {
		wantCode(t, target, send("GET", target, "X-Account", "alice"), http.StatusTooManyRequests, "daily_limit")
	}
	if n := f.sent.Load(); n != 0 {
		t.Errorf("%d requests sent, want none", n)
	}
	if w := send("POST", "/v1/tweets/12/like", "X-Account", "alice"); w.Code != http.StatusOK || f.sent.Load() != 1 {
		t.Errorf("write: status %d body %s, %d requests sent; want 200 and one", w.Code, w.Body, f.sent.Load())
	}
	if n := dailyCount(t, s); n != 1 {
		t.Errorf("%d reads counted, want 1", n)
	}
}

// TestFailedReadsCount checks a read x.com answers with nothing counts, because
// x.com counts it too, while a request refused before it is sent does not.
func TestFailedReadsCount(t *testing.T) {
	s, _, send := capRig(t, `{"data":{}}`, "2")
	wantCode(t, "bad count", send("GET", "/v1/users/12/tweets", "X-Count", "many"), http.StatusBadRequest, "invalid_request")
	if n := dailyCount(t, s); n != 0 {
		t.Errorf("%d reads counted after a refused request, want none", n)
	}
	for range 2 {
		wantCode(t, "unknown user", send("GET", "/v1/users/nobody"), http.StatusNotFound, "not_found")
	}
	wantCode(t, "at the cap", send("GET", "/v1/users/nobody"), http.StatusServiceUnavailable, "no_account")
}

// TestNamedReadRefusesUnreadableCap checks a cap that is not a number stops a
// read that names its account: read as 0 it would lift the cap.
func TestNamedReadRefusesUnreadableCap(t *testing.T) {
	_, f, send := capRig(t, emptyTimeline, "abc")
	wantCode(t, "unreadable cap", send("GET", "/v1/users/12/tweets", "X-Account", "alice"), http.StatusServiceUnavailable, "unavailable")
	if n := f.sent.Load(); n != 0 {
		t.Errorf("%d requests sent, want none", n)
	}
}

// TestBatchStopsAtTheDailyCap checks a batch pinned to an account that reaches
// its cap midway answers the tweets it read and names the users left.
func TestBatchStopsAtTheDailyCap(t *testing.T) {
	s := latestServer(t, &latestFake{left: map[string]int{"token": userTweetsLimit}})
	if err := s.store.SetSetting(store.SettingDailyRequestLimit, "2"); err != nil {
		t.Fatalf("set cap: %v", err)
	}
	ids, body := userIDs(t, 3)
	a := sendLatest(t, t.Context(), s, body, "X-Account", "alice")
	if !slices.Equal(a.read(), ids[:2]) {
		t.Errorf("read %v, want %v", a.read(), ids[:2])
	}
	a.expectUnread(t, ids[2])
}
