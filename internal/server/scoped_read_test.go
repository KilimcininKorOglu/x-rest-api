package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestAccountListReadsNeedAnAccount checks that the reads of an account's own
// block and mute lists, and of the followers it knows, refuse a request that
// names no account. Without the account-scoped flag they would rotate the pool
// and return whichever account's list came next; with an empty pool that path
// answers 503, not this 400.
func TestAccountListReadsNeedAnAccount(t *testing.T) {
	st := openPoolStore(t)
	s := &Server{store: st, pool: NewPool(st)}
	cases := map[string]http.HandlerFunc{
		"/v1/blocks":                         s.blockedAccounts,
		"/v1/mutes":                          s.mutedAccounts,
		"/v1/users/alice/followers-you-know": s.followersYouKnow,
	}
	for path, h := range cases {
		w := httptest.NewRecorder()
		h(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "needs a specific account") {
			t.Errorf("%s: status %d body %s, want 400 needing an account", path, w.Code, w.Body.String())
		}
	}
}
