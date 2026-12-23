package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// publicTweet is a reply of the credential-free embed surface for tweet 30.
var publicTweet = map[string]string{"tweet-result": `{"id_str":"30","text":"public"}`}

// pickRequests is one request of each way a route picks its account: a read the
// public fallback can serve, an account-scoped read, a batch read and a write.
var pickRequests = []struct {
	method, target, body string
	scoped               bool // needs one account, so a bound key names it
}{
	{http.MethodGet, "/v1/tweets/30", "", false},
	{http.MethodGet, "/v1/tweets/30/hidden", "", true},
	{http.MethodPost, "/v1/users/latest-tweets", `{"ids":["1001"]}`, false},
	{http.MethodPost, "/v1/tweets/30/like", "", true},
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

// enable turns the account on again, as the panel does.
func enable(t *testing.T, st *store.Store, label string) {
	t.Helper()
	a, err := st.GetAccountByLabel(label)
	if err != nil {
		t.Fatalf("get account %s: %v", label, err)
	}
	if err := st.UpdateAccount(a.ID, a.Label, a.AuthToken, a.CT0, true); err != nil {
		t.Fatalf("enable %s: %v", label, err)
	}
}

// TestDisabledAccountIsNotUsed checks an account that is turned off serves no
// request that names it, by X-Account or by the key's binding: the answer is
// 403, nothing is sent, and neither another account nor the public fallback
// takes its place. The same request goes out once the account is on again.
func TestDisabledAccountIsNotUsed(t *testing.T) {
	for _, rq := range pickRequests {
		callers := [][2]string{{"k-any", "alice"}, {"k-alice", "alice"}}
		if rq.scoped {
			callers = append(callers, [2]string{"k-alice", ""})
		}
		for _, c := range callers {
			t.Run(rq.method+" "+rq.target+" as "+c[0]+" naming "+c[1], func(t *testing.T) {
				rec := &opRecorder{t: t, anyRequest: true, byOp: publicTweet}
				h, st := boundKeyRouter(t, rec)
				disable(t, &Server{store: st}, "alice")
				w := sendAs(h, c[0], c[1], rq.method, rq.target, rq.body)
				expectRetryAfter(t, w, http.StatusForbidden, 0)
				if !strings.Contains(w.Body.String(), "disabled") {
					t.Errorf("body %s does not say the account is disabled", w.Body)
				}
				if used := usedAccounts(t, st); len(rec.ops) != 0 || len(used) != 0 {
					t.Errorf("sent %v with %v, want no request", rec.ops, used)
				}
				rec.ops = nil
				enable(t, st, "alice")
				w = sendAs(h, c[0], c[1], rq.method, rq.target, rq.body)
				if w.Code == http.StatusForbidden || len(rec.ops) == 0 {
					t.Errorf("status %d after the account is on again, want the request sent", w.Code)
				}
			})
		}
	}
}

// TestDisablingAnAccountStopsItsBatch checks turning an account off stops a
// batch that runs on it: no further request goes out, and the reply names the
// users left.
func TestDisablingAnAccountStopsItsBatch(t *testing.T) {
	f := &latestFake{left: map[string]int{"token": userTweetsLimit, "token-bob": userTweetsLimit}}
	s := latestServer(t, f, "bob")
	f.onRead = func() {
		if len(f.reads) == 2 {
			disable(t, s, "alice")
		}
	}
	_, body := userIDs(t, 4)
	a := sendLatest(t, t.Context(), s, body, "X-Account", "alice")
	a.expectUnread(t, "1004", "1003")
	if got := a.read(); !slices.Equal(got, []string{"1001", "1002"}) || len(f.reads) != 2 {
		t.Errorf("read %v with %d requests, want the first two users with two", got, len(f.reads))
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
