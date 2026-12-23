package server

import (
	"net/http"
	"slices"
	"testing"
	"time"
)

// TestCode88RestsTheAccount checks an account that gets "rate limit exceeded"
// (code 88) while its 15-minute budget is not used up, as at x.com's hidden
// 24-hour limit, stays enabled. A rotating read rests it on that operation for
// 15 minutes and goes on with the next account; a pinned read passes the 429 on
// with x.com's own wait (10 minutes in the fake) and locks nothing.
func TestCode88RestsTheAccount(t *testing.T) {
	cases := []struct {
		name, account string
		more          []string
		status        int
		wait          time.Duration
		served        []string // auth_token of every request
		locks         []string // operations alice is locked on
	}{
		{"next account answers", "", []string{"bob"}, http.StatusOK, 0, []string{"token", "token-bob"}, []string{"UserTweets"}},
		{"no other account", "", nil, http.StatusServiceUnavailable, 15 * time.Minute, []string{"token"}, []string{"UserTweets"}},
		{"pinned", "alice", []string{"bob"}, http.StatusTooManyRequests, 10 * time.Minute, []string{"token"}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &latestFake{daily: map[string]bool{"token": true}, left: map[string]int{"token-bob": userTweetsLimit}}
			s := latestServer(t, f, c.more...)
			expectRetryAfter(t, readUserTweets(s, c.account), c.status, c.wait)
			if !slices.Equal(f.tokens, c.served) {
				t.Errorf("requests went out as %v, want %v", f.tokens, c.served)
			}
			if got := locksOf(t, s.store, "alice"); !slices.Equal(got, c.locks) {
				t.Errorf("alice locks = %v, want %v", got, c.locks)
			}
			a, err := s.store.GetAccountByLabel("alice")
			if err != nil {
				t.Fatalf("get account: %v", err)
			}
			if !a.Enabled || a.ErrorMsg != "" {
				t.Errorf("alice enabled=%v reason=%q; want enabled with no reason", a.Enabled, a.ErrorMsg)
			}
		})
	}
}
