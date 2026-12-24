package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
)

// accountID returns the id of the account with this label.
func accountID(t *testing.T, s *Server, label string) int64 {
	t.Helper()
	a, err := s.store.GetAccountByLabel(label)
	if err != nil {
		t.Fatalf("get account %s: %v", label, err)
	}
	return a.ID
}

// lockFor locks the account on op for d.
func lockFor(t *testing.T, s *Server, label, op string, d time.Duration) {
	t.Helper()
	if err := s.store.LockAccountOp(accountID(t, s, label), op, time.Now().Add(d)); err != nil {
		t.Fatalf("lock %s: %v", label, err)
	}
}

// disable turns the account off.
func disable(t *testing.T, s *Server, label string) {
	t.Helper()
	if err := s.store.DisableAccount(accountID(t, s, label), "test"); err != nil {
		t.Fatalf("disable %s: %v", label, err)
	}
}

// capToday sets a daily cap of one request and uses it up for the account.
func capToday(t *testing.T, s *Server, label string) {
	t.Helper()
	if err := s.store.SetSetting(store.SettingDailyRequestLimit, "1"); err != nil {
		t.Fatalf("set cap: %v", err)
	}
	if ok, err := s.store.UseAccount(accountID(t, s, label), 1); err != nil || !ok {
		t.Fatalf("use %s: %v, %v", label, ok, err)
	}
}

// readUserTweets sends GET /v1/users/1001/tweets.
func readUserTweets(s *Server, account string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Path == "/v1/users/{handle}/tweets" {
			r.Get(rt.Path, rt.Handler)
		}
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, apiReq(http.MethodGet, "/v1/users/1001/tweets", "X-Account", account))
	return w
}

// expectRetryAfter checks w has the status and a Retry-After of want, give or
// take a few seconds, or none when want is 0.
func expectRetryAfter(t *testing.T, w *httptest.ResponseRecorder, status int, want time.Duration) {
	t.Helper()
	got := w.Header().Get("Retry-After")
	if w.Code != status {
		t.Errorf("status %d, want %d (body %s)", w.Code, status, w.Body)
	}
	if want == 0 {
		if got != "" {
			t.Errorf("Retry-After %q, want none", got)
		}
		return
	}
	secs, err := strconv.Atoi(got)
	if err != nil {
		t.Fatalf("Retry-After %q is not a number of seconds: %v", got, err)
	}
	if d := time.Duration(secs) * time.Second; d > want+time.Second || d < want-10*time.Second {
		t.Errorf("Retry-After %v, want %v", d, want)
	}
}

// TestRetryAfterNamesTheEarliestAccount checks a read no account can serve now
// says when the first one can: a pinned read waits for its own x.com reset (10
// minutes in the fake), a rotating one for the earliest lock on this operation
// or the end of the daily cap at midnight UTC. A disabled account and a lock on
// another operation do not count, and there is no header when no account will
// come free by itself or when another one is free already.
func TestRetryAfterNamesTheEarliestAccount(t *testing.T) {
	now := time.Now().UTC()
	midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, time.UTC).Sub(now)
	cases := []struct {
		name, account string
		more          []string
		setup         func(*testing.T, *Server)
		status        int
		want          time.Duration
	}{
		{"pinned", "alice", nil, nil, http.StatusTooManyRequests, 10 * time.Minute},
		{"only account just refused", "", nil, nil, http.StatusServiceUnavailable, cooldownRateLimit},
		{"every account just refused", "", []string{"bob", "carol"}, nil, http.StatusTooManyRequests, cooldownRateLimit},
		{"another account is free", "", []string{"bob", "carol", "dave"}, nil, http.StatusTooManyRequests, 0},
		{"earliest lock", "", []string{"bob"}, func(t *testing.T, s *Server) {
			lockFor(t, s, "alice", "UserTweets", 40*time.Minute)
			lockFor(t, s, "bob", "UserTweets", 20*time.Minute)
			lockFor(t, s, "bob", "SearchTimeline", 5*time.Minute)
		}, http.StatusServiceUnavailable, 20 * time.Minute},
		{"disabled account", "", []string{"bob"}, func(t *testing.T, s *Server) {
			lockFor(t, s, "alice", "UserTweets", 40*time.Minute)
			lockFor(t, s, "bob", "UserTweets", 20*time.Minute)
			disable(t, s, "bob")
		}, http.StatusServiceUnavailable, 40 * time.Minute},
		{"no account left", "", nil, func(t *testing.T, s *Server) { disable(t, s, "alice") }, http.StatusServiceUnavailable, 0},
		{"daily cap", "", nil, func(t *testing.T, s *Server) {
			lockFor(t, s, "alice", "UserTweets", time.Second)
			capToday(t, s, "alice")
		}, http.StatusServiceUnavailable, midnight},
		{"daily cap, pinned", "alice", []string{"bob"}, func(t *testing.T, s *Server) {
			capToday(t, s, "alice")
		}, http.StatusTooManyRequests, midnight},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := latestServer(t, &latestFake{left: map[string]int{}}, c.more...)
			if c.setup != nil {
				c.setup(t, s)
			}
			expectRetryAfter(t, readUserTweets(s, c.account), c.status, c.want)
		})
	}
}

// TestUnknownAccountGetsNoRetryAfter checks a read pinned to an account that
// does not exist gets no Retry-After, whatever is locked: waiting does not help.
func TestUnknownAccountGetsNoRetryAfter(t *testing.T) {
	s := latestServer(t, &latestFake{left: map[string]int{}})
	lockFor(t, s, "alice", "UserTweets", 20*time.Minute)
	w := readUserTweets(s, "nobody")
	if got := w.Header().Get("Retry-After"); w.Code < 400 || got != "" {
		t.Errorf("status %d Retry-After %q; want an error without Retry-After", w.Code, got)
	}
}

// TestFeedTellsWhenToRetry checks a feed no account can serve passes the wait
// on, because a feed reader polls and honors Retry-After.
func TestFeedTellsWhenToRetry(t *testing.T) {
	g := newFeedRig(t)
	_, token := g.create("k-alice", userFeed)
	lockFor(t, g.s, "alice", "UserTweets", 20*time.Minute)
	expectRetryAfter(t, g.send(http.MethodGet, "/feeds/"+token, ""), http.StatusServiceUnavailable, 20*time.Minute)
}

// TestRetryAfterIsDocumented checks the error reply of every operation in the
// API document names the Retry-After header.
func TestRetryAfterIsDocumented(t *testing.T) {
	s := &Server{}
	if err := s.buildSpec(s.v1Routes()); err != nil {
		t.Fatalf("buildSpec: %v", err)
	}
	var doc struct {
		Paths map[string]map[string]struct {
			Responses map[string]struct {
				Headers map[string]any `json:"headers"`
			} `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(s.spec, &doc); err != nil {
		t.Fatalf("decode spec: %v", err)
	}
	for p, methods := range doc.Paths {
		for method, op := range methods {
			if op.Responses["default"].Headers["Retry-After"] == nil {
				t.Errorf("%s %s: the error reply does not name Retry-After", method, p)
			}
		}
	}
}
