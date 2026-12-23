package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// rotationServer returns a server with the accounts alice, bob, carol and dave,
// one more than a read may try, and the public fallback on or off.
func rotationServer(t *testing.T, fallback bool) *Server {
	t.Helper()
	s := rawServer(t, &opRecorder{t: t})
	for _, label := range []string{"bob", "carol", "dave"} {
		if _, err := s.store.CreateAccount(label, "token-"+label, "ct0", true); err != nil {
			t.Fatalf("create account %s: %v", label, err)
		}
	}
	if err := s.store.SetSetting(store.SettingPublicFallback, fmt.Sprint(fallback)); err != nil {
		t.Fatalf("set public fallback: %v", err)
	}
	return s
}

// TestReadLoopRules checks how a read that fails on every account ends, by the
// rotation rules: a rate limit moves on to at most 3 accounts and locks each,
// unless X-Account pins one; a missing item and an anti-bot page end the read
// at once; the public fallback answers a refusal (401 or 403) and a read that
// ran out of accounts to try, but no other failure.
func TestReadLoopRules(t *testing.T) {
	limited := &xapi.UpstreamError{Status: 429, Msg: "Rate limit exceeded"}
	denied := &xapi.UpstreamError{Status: 403, Code: 37, Msg: "Forbidden"}
	cases := []struct {
		name     string
		err      error
		account  string
		fallback bool
		status   int
		tries    int
		locked   int
		public   bool
	}{
		{"missing item", errNotFound, "", true, http.StatusNotFound, 1, 0, false},
		{"anti-bot page", &xapi.UpstreamError{Status: 403, HTML: true}, "", true, http.StatusBadGateway, 1, 0, false},
		{"refused", denied, "", true, http.StatusOK, 1, 0, true},
		{"refused, fallback off", denied, "", false, http.StatusForbidden, 1, 0, false},
		{"server error", &xapi.UpstreamError{Status: 500, Msg: "Internal"}, "", true, http.StatusInternalServerError, 1, 0, false},
		{"rate limit", limited, "", false, http.StatusTooManyRequests, 3, 3, false},
		{"rate limit, fallback on", limited, "", true, http.StatusOK, 3, 3, true},
		{"rate limit, pinned", limited, "alice", true, http.StatusTooManyRequests, 1, 0, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := rotationServer(t, c.fallback)
			tries, public := 0, false
			w := httptest.NewRecorder()
			s.serveReadPub(w, apiReq(http.MethodGet, "/v1/x", "X-Account", c.account), false, "TweetDetail",
				func(*xapi.XClient) (any, string, error) { tries++; return nil, "", c.err },
				func() (any, error) { public = true; return "public", nil })
			if w.Code != c.status || tries != c.tries || public != c.public {
				t.Errorf("status %d, %d tries, public %v; want %d, %d, %v", w.Code, tries, public, c.status, c.tries, c.public)
			}
			if got := lockedAccounts(t, s); got != c.locked {
				t.Errorf("%d accounts locked, want %d", got, c.locked)
			}
		})
	}
}

// lockedAccounts returns how many accounts hold a lock on some op.
func lockedAccounts(t *testing.T, s *Server) int {
	t.Helper()
	locks, err := s.store.ActiveLocksByAccount()
	if err != nil {
		t.Fatalf("ActiveLocksByAccount: %v", err)
	}
	return len(locks)
}
