package server

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"x-rest-api/internal/store"
)

// boundKeyRouter is the served root handler of a server with the accounts
// alice and bob, the key "k-alice" bound to alice and the unbound key "k-any".
// Both keys may write, and writes and the public fallback are on, so nothing
// but the account binding can refuse a request.
func boundKeyRouter(t *testing.T, rec *opRecorder) (http.Handler, *store.Store) {
	t.Helper()
	s := rawServer(t, rec)
	if _, err := s.store.CreateAccount("bob", "token-b", "ct0-b", true); err != nil {
		t.Fatalf("create account: %v", err)
	}
	alice, err := s.store.GetAccountByLabel("alice")
	if err != nil {
		t.Fatalf("get account: %v", err)
	}
	for key, bound := range map[string]*int64{"k-alice": &alice.ID, "k-any": nil} {
		if _, err := s.store.CreateAPIKey(key, key, true, bound); err != nil {
			t.Fatalf("create key: %v", err)
		}
	}
	for _, name := range []string{store.SettingEnableWrites, store.SettingPublicFallback} {
		if err := s.store.SetSetting(name, "true"); err != nil {
			t.Fatalf("set %s: %v", name, err)
		}
	}
	h, err := s.Routes(http.NotFoundHandler())
	if err != nil {
		t.Fatalf("routes: %v", err)
	}
	return h, s.store
}

// usedAccounts returns the labels of the accounts that served a read.
func usedAccounts(t *testing.T, st *store.Store) []string {
	t.Helper()
	accts, err := st.ListAccounts()
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	var used []string
	for _, a := range accts {
		if a.LastUsedAt != nil {
			used = append(used, a.Label)
		}
	}
	return used
}

// TestBoundKeyRefusesAnotherAccount checks a key bound to alice cannot act as
// another account by naming it in X-Account: an account-scoped read, an
// ordinary read and a write all answer 403 and nothing reaches x.com. An
// account that does not exist gets the same answer, so the key cannot find out
// which accounts the server holds.
func TestBoundKeyRefusesAnotherAccount(t *testing.T) {
	requests := []struct{ method, target string }{
		{http.MethodGet, "/v1/tweets/30/hidden"},
		{http.MethodGet, "/v1/tweets/30"},
		{http.MethodPost, "/v1/tweets/30/like"},
	}
	for _, rq := range requests {
		var bodies []string
		for _, account := range []string{"bob", "nobody"} {
			rec := &opRecorder{t: t, anyRequest: true}
			h, st := boundKeyRouter(t, rec)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, apiReq(rq.method, rq.target, "Authorization", "Bearer k-alice", "X-Account", account))
			if w.Code != http.StatusForbidden || len(rec.ops) != 0 {
				t.Errorf("%s %s as %s: status %d ops %v; want 403 and no x.com call", rq.method, rq.target, account, w.Code, rec.ops)
			}
			if used := usedAccounts(t, st); len(used) != 0 {
				t.Errorf("%s %s as %s used %v, want no account", rq.method, rq.target, account, used)
			}
			bodies = append(bodies, w.Body.String())
		}
		if bodies[0] != bodies[1] {
			t.Errorf("%s %s tells an existing account from a missing one: %q, %q", rq.method, rq.target, bodies[0], bodies[1])
		}
	}
}

// TestKeyBindingPicksTheAccount checks which account serves a permitted read:
// the bound account with or without its own label, the rotation for an
// ordinary read that names none, and any account for an unbound key.
func TestKeyBindingPicksTheAccount(t *testing.T) {
	const scoped, ordinary = "/v1/tweets/30/hidden", "/v1/tweets/30/quotes"
	cases := []struct {
		name, key, target, account string
		want                       []string
	}{
		{"bound, scoped", "k-alice", scoped, "", []string{"alice"}},
		{"bound, scoped, own label", "k-alice", scoped, "alice", []string{"alice"}},
		{"bound, ordinary, own label", "k-alice", ordinary, "alice", []string{"alice"}},
		{"bound, ordinary", "k-alice", ordinary, "", []string{"alice", "bob"}},
		{"unbound, scoped", "k-any", scoped, "bob", []string{"bob"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, st := boundKeyRouter(t, &opRecorder{t: t})
			for range 2 {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, apiReq(http.MethodGet, tc.target, "Authorization", "Bearer "+tc.key, "X-Account", tc.account, "Accept", mediaRaw))
				if w.Code != http.StatusOK {
					t.Fatalf("status %d body %s, want 200", w.Code, w.Body.String())
				}
			}
			if used := usedAccounts(t, st); !slices.Equal(used, tc.want) {
				t.Errorf("two reads used %v, want %v", used, tc.want)
			}
		})
	}
}
