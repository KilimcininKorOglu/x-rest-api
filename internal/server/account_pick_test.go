package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// publicTweet is a reply of the credential-free embed surface for tweet 30.
var publicTweet = map[string]string{"tweet-result": `{"id_str":"30","text":"public"}`}

// pickRequests is one request of each way a route picks its account: a read the
// public fallback can serve, an account-scoped read, a batch read and a write.
var pickRequests = []struct{ method, target, body string }{
	{http.MethodGet, "/v1/tweets/30", ""},
	{http.MethodGet, "/v1/tweets/30/hidden", ""},
	{http.MethodPost, "/v1/users/latest-tweets", `{"ids":["1001"]}`},
	{http.MethodPost, "/v1/tweets/30/like", ""},
}

// sendAs sends a request with an API key and an X-Account header.
func sendAs(h http.Handler, key, account, method, target, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+key)
	r.Header.Set("X-Account", account)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// TestUnknownAccountIsTheCallersMistake checks an X-Account that names no
// account answers 400 and says which header is wrong, without a database error
// and without Retry-After. Nothing is sent, and the public fallback does not
// answer in its place although it is on.
func TestUnknownAccountIsTheCallersMistake(t *testing.T) {
	for _, rq := range pickRequests {
		rec := &opRecorder{t: t, anyRequest: true, byOp: publicTweet}
		h, st := boundKeyRouter(t, rec)
		w := sendAs(h, "k-any", "example_typo", rq.method, rq.target, rq.body)
		body := w.Body.String()
		if w.Code != http.StatusBadRequest || !strings.Contains(body, "X-Account") || strings.Contains(body, "sql") {
			t.Errorf("%s %s: status %d body %s; want 400 naming X-Account", rq.method, rq.target, w.Code, body)
		}
		if got := w.Header().Get("Retry-After"); got != "" {
			t.Errorf("%s %s: Retry-After %q, want none", rq.method, rq.target, got)
		}
		if used := usedAccounts(t, st); len(rec.ops) != 0 || len(used) != 0 {
			t.Errorf("%s %s sent %v with %v, want no request", rq.method, rq.target, rec.ops, used)
		}
	}
}

// TestPublicFallbackServesAnEmptyPool checks the fallback still answers a read
// that names no account when no account is left.
func TestPublicFallbackServesAnEmptyPool(t *testing.T) {
	rec := &opRecorder{t: t, anyRequest: true, byOp: publicTweet}
	h, st := boundKeyRouter(t, rec)
	for _, label := range []string{"alice", "bob"} {
		disable(t, &Server{store: st}, label)
	}
	w := sendAs(h, "k-any", "", http.MethodGet, "/v1/tweets/30", "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"public"`) {
		t.Errorf("status %d body %s, want the public tweet", w.Code, w.Body.String())
	}
}

// TestAccountLookupFailureHidesTheCause checks a database that cannot be read
// answers 503 with no database text, and that the log keeps the cause.
func TestAccountLookupFailureHidesTheCause(t *testing.T) {
	for _, account := range []string{"alice", ""} {
		s := latestServer(t, &latestFake{left: map[string]int{}})
		if err := s.store.Close(); err != nil {
			t.Fatalf("close store: %v", err)
		}
		buf := captureLog(t)
		w := readUserTweets(s, account)
		if body := w.Body.String(); w.Code != http.StatusServiceUnavailable || strings.Contains(body, "database") {
			t.Errorf("X-Account %q: status %d body %s; want 503 without the cause", account, w.Code, body)
		}
		if !strings.Contains(buf.String(), "database is closed") {
			t.Errorf("X-Account %q: log %q lacks the cause", account, buf.String())
		}
	}
}
