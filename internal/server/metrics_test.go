package server

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// metricsRig is the full router over a store at a known path, with the account
// alice (auth_token "token"), the key k-any, and x.com faked by fake.
type metricsRig struct {
	t      *testing.T
	s      *Server
	h      http.Handler
	dbPath string
}

func newMetricsRig(t *testing.T, fake *latestFake, more ...string) *metricsRig {
	t.Helper()
	fake.t = t
	g := &metricsRig{t: t, dbPath: filepath.Join(t.TempDir(), "metrics.db")}
	st, err := store.Open(g.dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	for _, label := range append([]string{"alice"}, more...) {
		token := "token-" + label
		if label == "alice" {
			token = "token"
		}
		if _, err := st.CreateAccount(label, token, "ct0", true); err != nil {
			t.Fatalf("create account %s: %v", label, err)
		}
	}
	if _, err := st.CreateAPIKey("any-key", "k-any", false, nil); err != nil {
		t.Fatalf("create key: %v", err)
	}
	g.s = NewServer(st, xapi.NewSessionWithClient(fake, "pinned"))
	if g.h, err = g.s.Routes(http.NotFoundHandler()); err != nil {
		t.Fatalf("routes: %v", err)
	}
	return g
}

// send serves one request with the Authorization header auth ("" sends none).
func (g *metricsRig) send(method, target, auth string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	if auth != "" {
		r.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, r)
	return w
}

// scrape reads /metrics with the valid key.
func (g *metricsRig) scrape() string {
	g.t.Helper()
	w := g.send(http.MethodGet, "/metrics", "Bearer k-any")
	if w.Code != http.StatusOK {
		g.t.Fatalf("GET /metrics: status %d body %s, want 200", w.Code, w.Body)
	}
	if got := w.Header().Get("Content-Type"); !strings.HasPrefix(got, "text/plain; version=0.0.4") {
		g.t.Errorf("Content-Type %q, want the Prometheus text format 0.0.4", got)
	}
	return w.Body.String()
}

// expectSamples checks every sample line is in the scrape.
func expectSamples(t *testing.T, scrape string, samples ...string) {
	t.Helper()
	for _, s := range samples {
		if !strings.Contains(scrape, "\n"+s+"\n") {
			t.Errorf("the scrape lacks %s", s)
		}
	}
	if t.Failed() {
		t.Logf("scrape:\n%s", scrape)
	}
}

// TestMetricsNeedAnAPIKey checks /metrics takes the same Bearer key as /v1: a
// missing, unknown or disabled key gets 401 and no number.
func TestMetricsNeedAnAPIKey(t *testing.T) {
	g := newMetricsRig(t, &latestFake{})
	id, err := g.s.store.CreateAPIKey("off", "k-off", false, nil)
	if err != nil {
		t.Fatalf("create key: %v", err)
	}
	if err := g.s.store.UpdateAPIKey(id, "off", false, false, nil); err != nil {
		t.Fatalf("disable key: %v", err)
	}
	for _, auth := range []string{"", "Bearer nope", "Bearer k-off", "k-any"} {
		w := g.send(http.MethodGet, "/metrics", auth)
		if w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "x_rest_api") {
			t.Errorf("Authorization %q: status %d body %s, want 401 and no metric", auth, w.Code, w.Body)
		}
	}
	if w := g.send(http.MethodHead, "/metrics", "Bearer k-any"); w.Code != http.StatusOK {
		t.Errorf("HEAD: status %d, want 200", w.Code)
	}
}

// TestMetricsCountARotatedRead checks one read that alice is refused (429) and
// bob answers counts as one 200 for the client and one x.com error, and that
// alice then rests on the operation. A request refused before its route is known
// counts too, and a scrape leaves no row in the request log.
func TestMetricsCountARotatedRead(t *testing.T) {
	g := newMetricsRig(t, &latestFake{daily: map[string]bool{"token": true}, left: map[string]int{"token-bob": 50}}, "bob")
	if w := g.send(http.MethodGet, "/v1/users/1001/tweets", "Bearer k-any"); w.Code != http.StatusOK {
		t.Fatalf("read: status %d body %s", w.Code, w.Body)
	}
	g.send(http.MethodGet, "/v1/users/1001/tweets", "Bearer nope")
	before, err := g.s.store.CountLogs()
	if err != nil {
		t.Fatalf("count logs: %v", err)
	}
	expectSamples(t, g.scrape(),
		"# TYPE x_rest_api_http_requests_total counter",
		`x_rest_api_http_requests_total{route="/v1/users/{handle}/tweets",method="GET",status="200"} 1`,
		`x_rest_api_http_requests_total{route="/v1/*",method="GET",status="401"} 1`,
		"# TYPE x_rest_api_http_request_duration_seconds histogram",
		`x_rest_api_http_request_duration_seconds_bucket{route="/v1/users/{handle}/tweets",method="GET",le="60"} 1`,
		`x_rest_api_http_request_duration_seconds_bucket{route="/v1/users/{handle}/tweets",method="GET",le="+Inf"} 1`,
		`x_rest_api_http_request_duration_seconds_count{route="/v1/users/{handle}/tweets",method="GET"} 1`,
		`x_rest_api_upstream_errors_total{operation="UserTweets",status="429"} 1`,
		`x_rest_api_account_locks{operation="UserTweets"} 1`,
		`x_rest_api_accounts{state="ready"} 2`,
	)
	after, err := g.s.store.CountLogs()
	if err != nil {
		t.Fatalf("count logs: %v", err)
	}
	if after != before {
		t.Errorf("the scrape wrote %d request log rows, want none", after-before)
	}
}

// TestMetricsShowNothingACallerSent checks no value from a request and no account
// or key reaches a label: a caller without a key could otherwise add a series
// per request, and a feed token would open its feed.
func TestMetricsShowNothingACallerSent(t *testing.T) {
	g := newMetricsRig(t, &latestFake{left: map[string]int{"token": 50}})
	g.send(http.MethodGet, "/v1/users/1001/tweets", "Bearer k-any")
	g.send(http.MethodGet, "/feeds/secretfeedtoken", "")
	g.send(http.MethodGet, "/wp-login.php", "")
	g.send(http.MethodGet, "/v1/made-up", "Bearer k-any")
	g.send("BREW", "/v1/users/1001/tweets", "Bearer k-any")
	got := g.scrape()
	expectSamples(t, got,
		`x_rest_api_http_requests_total{route="/feeds/{token}",method="GET",status="404"} 1`,
		`x_rest_api_http_requests_total{route="unmatched",method="GET",status="404"} 1`,
	)
	if !strings.Contains(got, `method="other",status="405"} 1`) {
		t.Errorf("a made-up method is not counted as other:\n%s", got)
	}
	for _, leak := range []string{"1001", "secretfeedtoken", "wp-login", "made-up", "BREW", "alice", "any-key", "k-any"} {
		if strings.Contains(got, leak) {
			t.Errorf("the scrape shows %q", leak)
		}
	}
}

// TestMetricsAccountStates checks every account is in one state, and that the
// locks count only accounts that could serve, so ready minus locks is the number
// of accounts free for an operation.
func TestMetricsAccountStates(t *testing.T) {
	g := newMetricsRig(t, &latestFake{}, "bob", "carol", "dave")
	capToday(t, g.s, "alice")
	disable(t, g.s, "bob")
	for _, label := range []string{"alice", "bob", "carol"} {
		lockFor(t, g.s, label, "SearchTimeline", time.Hour)
	}
	expectSamples(t, g.scrape(),
		`x_rest_api_accounts{state="ready"} 2`,
		`x_rest_api_accounts{state="daily_cap"} 1`,
		`x_rest_api_accounts{state="disabled"} 1`,
		`x_rest_api_account_locks{operation="SearchTimeline"} 1`,
	)
}

// TestMetricsCountEveryKindOfUpstreamCall checks a refused write, a refused
// account test and a request x.com never answered count as x.com errors.
func TestMetricsCountEveryKindOfUpstreamCall(t *testing.T) {
	g := newMetricsRig(t, &latestFake{})
	g.s.applyWriteEffect(t.Context(), 1, "CreateTweet", &xapi.UpstreamError{Op: "CreateTweet", Status: 403, Code: 226})
	g.s.failedOutcome(t.Context(), &xapi.TransportError{Err: errors.New("proxy is down")}, 1, "Followers", true, nil)
	g.s.sess = xapi.NewSessionWithClient(&probeFake{viewerStatus: http.StatusServiceUnavailable, viewer: "busy"}, "pinned")
	if _, _, err := g.s.ProbeAccount(1); err == nil {
		t.Fatal("ProbeAccount passed, want x.com's 503")
	}
	expectSamples(t, g.scrape(),
		`x_rest_api_upstream_errors_total{operation="CreateTweet",status="403"} 1`,
		`x_rest_api_upstream_errors_total{operation="Followers",status="none"} 1`,
		`x_rest_api_upstream_errors_total{operation="Viewer",status="503"} 1`,
	)
}

// unreachable is a client whose requests never get an answer.
type unreachable struct{ tls_client.HttpClient }

func (unreachable) Do(*fhttp.Request) (*fhttp.Response, error) {
	return nil, errors.New("no route to host")
}

// TestMetricsCountAccountlessReads checks the reads that use no account count
// their x.com errors too, and that the 429 the server gives by itself until
// x.com's reset time does not count: no request was sent.
func TestMetricsCountAccountlessReads(t *testing.T) {
	g := newMetricsRig(t, &latestFake{})
	reset := strconv.FormatInt(time.Now().Add(10*time.Minute).Unix(), 10)
	page := &synPageClient{status: http.StatusTooManyRequests, body: "Rate limit exceeded\n", reset: reset}
	g.s.sess = xapi.NewSessionWithClient(page, "pinned")
	for range 2 {
		if w := g.send(http.MethodGet, "/v1/users/alice/tweets/syndication", "Bearer k-any"); w.Code != http.StatusTooManyRequests {
			t.Fatalf("syndication: status %d body %s, want 429", w.Code, w.Body)
		}
	}
	g.s.sess = xapi.NewSessionWithClient(unreachable{}, "pinned")
	if w := g.send(http.MethodPost, "/v1/tweets/11/oembed", "Bearer k-any"); w.Code != http.StatusBadGateway {
		t.Fatalf("oembed: status %d body %s, want 502", w.Code, w.Body)
	}
	if page.calls != 1 {
		t.Fatalf("x.com got %d syndication requests, want 1", page.calls)
	}
	expectSamples(t, g.scrape(),
		`x_rest_api_upstream_errors_total{operation="SyndicationProfile",status="429"} 1`,
		`x_rest_api_upstream_errors_total{operation="OEmbed",status="none"} 1`,
	)
}

// TestMetricsCountRefreshesAndLostLogRows checks queryId refreshes count by
// result, both from 0, and that a request whose log row cannot be written counts.
func TestMetricsCountRefreshesAndLostLogRows(t *testing.T) {
	g := newMetricsRig(t, &latestFake{left: map[string]int{"token": 50}})
	expectSamples(t, g.scrape(),
		`x_rest_api_queryid_refreshes_total{result="success"} 0`,
		`x_rest_api_queryid_refreshes_total{result="failure"} 0`,
		`x_rest_api_request_log_failures_total 0`,
	)
	g.s.SetRefresh(func() (int, error) { return 0, errors.New("home page unavailable") })
	triggerAndWait(t, g.s)
	g.s.SetRefresh(func() (int, error) { return 1, nil })
	triggerAndWait(t, g.s)

	db, err := sql.Open("sqlite", g.dbPath)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Errorf("close database: %v", err)
		}
	}()
	if _, err := db.Exec(`DROP TABLE request_logs`); err != nil {
		t.Fatalf("drop request_logs: %v", err)
	}
	g.send(http.MethodGet, "/v1/users/1001/tweets", "Bearer k-any")
	expectSamples(t, g.scrape(),
		`x_rest_api_queryid_refreshes_total{result="success"} 1`,
		`x_rest_api_queryid_refreshes_total{result="failure"} 1`,
		`x_rest_api_request_log_failures_total 1`,
	)
}

// TestMetricsFailWithoutTheAccounts checks a scrape that cannot read the pool
// state is a 500 with no sample: a partial scrape would look like an empty pool.
func TestMetricsFailWithoutTheAccounts(t *testing.T) {
	g := newMetricsRig(t, &latestFake{})
	if err := g.s.store.SetSetting(store.SettingDailyRequestLimit, "many"); err != nil {
		t.Fatalf("set cap: %v", err)
	}
	logged := captureLog(t)
	w := g.send(http.MethodGet, "/metrics", "Bearer k-any")
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "x_rest_api") {
		t.Errorf("status %d body %s, want 500 and no sample", w.Code, w.Body)
	}
	if !strings.Contains(logged.String(), "metrics: ") {
		t.Errorf("log %q does not name the failure", logged)
	}
}
