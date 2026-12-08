package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// TestVoteTweetRefusesBadBody checks a vote body that is not JSON or names no
// option 1 to 4 is answered 400 before any account is picked: the Server is
// empty, so reaching the write guard would panic.
func TestVoteTweetRefusesBadBody(t *testing.T) {
	bodies := []string{"", "{", "[]", `{}`, `{"choice": 0}`, `{"choice": -1}`, `{"choice": 5}`, `{"choice": "2"}`, `{"choice": 2.5}`, `{"choice": 99999999999999999999}`}
	for _, body := range bodies {
		req := httptest.NewRequest(http.MethodPost, "/v1/tweets/20/vote", strings.NewReader(body))
		w := httptest.NewRecorder()
		(&Server{}).voteTweet(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("body %q: status %d body %s, want 400", body, w.Code, w.Body.String())
		}
	}
}

// TestFailVoteAnswersMissingTweetWith404 checks a vote on a tweet x.com does
// not have is a 404 for the caller, not the 502 an unknown error gets.
func TestFailVoteAnswersMissingTweetWith404(t *testing.T) {
	w := httptest.NewRecorder()
	err := fmt.Errorf("PollVote 20: %w", xapi.ErrTweetNotFound)
	(&Server{}).failVote(w, httptest.NewRequest(http.MethodPost, "/v1/tweets/20/vote", nil), 1, err)
	if w.Code != http.StatusNotFound {
		t.Errorf("status %d body %s, want 404", w.Code, w.Body.String())
	}
}

// voteGuardServer returns a server over a fresh store holding one enabled
// account, with writes switched on or off.
func voteGuardServer(t *testing.T, writes bool) *Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "vote.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	if _, err := st.CreateAccount("alice", "token", "ct0", true); err != nil {
		t.Fatalf("create account: %v", err)
	}
	if err := st.SetSetting(store.SettingEnableWrites, fmt.Sprint(writes)); err != nil {
		t.Fatalf("set enable_writes: %v", err)
	}
	return NewServer(st, nil)
}

// assertAccountUntouched checks the refused vote left the only account enabled.
func assertAccountUntouched(t *testing.T, s *Server) {
	t.Helper()
	accts, err := s.store.ListAccounts()
	if err != nil {
		t.Fatalf("list accounts: %v", err)
	}
	if len(accts) != 1 || !accts[0].Enabled {
		t.Errorf("accounts after refusal = %+v, want the one enabled account", accts)
	}
}

// TestVoteTweetRefusedWhenWritesDisabled checks a valid vote is refused with
// 403 while writes are off, before any account or upstream call.
func TestVoteTweetRefusedWhenWritesDisabled(t *testing.T) {
	s := voteGuardServer(t, false)
	req, ri := withReqInfo(httptest.NewRequest(http.MethodPost, "/v1/tweets/20/vote", strings.NewReader(`{"choice": 1}`)))
	ri.apiKey = &store.APIKey{CanWrite: true}
	w := httptest.NewRecorder()
	s.voteTweet(w, req)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "writes are disabled") {
		t.Errorf("status %d body %s, want 403 writes are disabled", w.Code, w.Body.String())
	}
	assertAccountUntouched(t, s)
}

// TestVoteTweetRefusesReadOnlyKey checks a key without write permission cannot
// vote even while writes are on.
func TestVoteTweetRefusesReadOnlyKey(t *testing.T) {
	s := voteGuardServer(t, true)
	req, ri := withReqInfo(httptest.NewRequest(http.MethodPost, "/v1/tweets/20/vote", strings.NewReader(`{"choice": 1}`)))
	ri.apiKey = &store.APIKey{CanWrite: false}
	w := httptest.NewRecorder()
	s.voteTweet(w, req)
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "not allowed to write") {
		t.Errorf("status %d body %s, want 403 not allowed to write", w.Code, w.Body.String())
	}
	assertAccountUntouched(t, s)
}
