package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// wantCode checks a failure has the status and the code the API document gives
// its cause.
func wantCode(t *testing.T, label string, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	var reply struct {
		Error struct{ Code, Message string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Errorf("%s: body %q: %v", label, w.Body, err)
	}
	if w.Code != status || reply.Error.Code != code || reply.Error.Message == "" {
		t.Errorf("%s: status %d body %s, want %d with code %s and a message", label, w.Code, w.Body, status, code)
	}
}

// codeRig is a server with the account alice, the disabled account bob, the
// read-only key k-read and the key k-alice, which may write and is bound to
// alice.
func codeRig(t *testing.T) (*Server, func(label, method, target string, status int, code string, kv ...string)) {
	t.Helper()
	h, s := fullRouter(t, &opRecorder{t: t})
	if _, err := s.store.CreateAccount("bob", "token-b", "ct0-b", false); err != nil {
		t.Fatalf("create account: %v", err)
	}
	alice := accountID(t, s, "alice")
	if _, err := s.store.CreateAPIKey("writer", "k-alice", true, &alice); err != nil {
		t.Fatalf("create key: %v", err)
	}
	return s, func(label, method, target string, status int, code string, kv ...string) {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, apiReq(method, target, kv...))
		wantCode(t, label, w, status, code)
	}
}

// TestRefusalsCarryTheirCode checks causes that share a status have codes of
// their own, so a client needs no message text to tell them apart.
func TestRefusalsCarryTheirCode(t *testing.T) {
	const tweets, own, like = "/v1/users/12/tweets", "/v1/me/bookmarks", "/v1/tweets/12/like"
	const auth, reader, writer = "Authorization", "Bearer k-read", "Bearer k-alice"
	s, send := codeRig(t)
	send("no key", "GET", tweets, 401, "unauthorized")
	send("query string", "GET", tweets+"?count=5", 400, "invalid_request", auth, reader)
	send("bad count", "GET", tweets, 400, "invalid_request", auth, reader, "X-Count", "many")
	send("unknown path", "GET", "/v1/nope", 404, "not_found", auth, reader)
	send("wrong method", "GET", "/v1/me/analytics", 405, "method_not_allowed", auth, reader)
	send("unknown form", "GET", tweets, 406, "not_acceptable", auth, reader, "Accept", "application/xml")
	send("no account", "GET", own, 400, "account_required", auth, reader)
	send("unknown account", "GET", own, 400, "unknown_account", auth, reader, "X-Account", "carol")
	send("disabled account", "GET", own, 403, "account_disabled", auth, reader, "X-Account", "bob")
	send("other account", "GET", own, 403, "other_account", auth, writer, "X-Account", "bob")
	send("writes off", "POST", like, 403, "writes_disabled", auth, writer)

	if err := s.store.SetSetting(store.SettingEnableWrites, "true"); err != nil {
		t.Fatalf("enable writes: %v", err)
	}
	send("read-only key", "POST", like, 403, "write_not_allowed", auth, reader, "X-Account", "alice")
	disable(t, s, "alice")
	send("empty pool", "GET", tweets, 503, "no_account", auth, reader)
	if err := s.store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	send("closed database", "GET", tweets, 503, "unavailable", auth, reader)
}

// TestFailuresCarryTheirCode checks x.com's own refusals are upstream errors:
// its 401 is about an account's cookies, not about the caller's API key.
func TestFailuresCarryTheirCode(t *testing.T) {
	for _, c := range []struct {
		err    error
		status int
		code   string
	}{
		{&xapi.UpstreamError{Status: 401}, 401, "upstream_error"},
		{&xapi.UpstreamError{Status: 403}, 403, "upstream_error"},
		{&xapi.UpstreamError{Status: 404}, 404, "upstream_error"},
		{&xapi.UpstreamError{Status: 422}, 422, "upstream_error"},
		{&xapi.UpstreamError{Status: 500}, 500, "upstream_error"},
		{&xapi.UpstreamError{Status: 429}, 429, "rate_limited"},
		{&xapi.UpstreamError{Status: 200, Refused: true}, 429, "rate_limited"},
		{fmt.Errorf("read: %w", xapi.ErrBadInput), 400, "invalid_request"},
		{xapi.ErrUserNotFound, 404, "not_found"},
		{xapi.ErrDMRefused, 403, "forbidden"},
		{xapi.ErrConflict, 409, "conflict"},
		{ErrStopping, 503, "stopping"},
		{errors.New("unexpected end of JSON input"), 502, "upstream_error"},
	} {
		w := httptest.NewRecorder()
		fail(w, apiReq(http.MethodGet, "/v1/users/12/tweets"), c.err)
		wantCode(t, c.err.Error(), w, c.status, c.code)
	}
	w := httptest.NewRecorder()
	failLocal(w, apiReq(http.MethodGet, "/v1/feeds"), errors.New("disk full"))
	wantCode(t, "local failure", w, 500, "internal_error")
	w = httptest.NewRecorder()
	feedFailed.write(w)
	wantCode(t, "feed failure", w, 500, "internal_error")
}

// TestReplyNamesItsRequest checks the id in X-Request-Id leads to the request in
// both logs, and that the server makes it: a caller's own id could imitate
// another request or write into the log.
func TestReplyNamesItsRequest(t *testing.T) {
	g := newFeedRig(t)
	form := regexp.MustCompile(`^[0-9a-f]{16}$`)
	seen := map[string]bool{}
	for range 2 {
		g.access.Reset()
		w := g.send(http.MethodGet, "/v1/users/12/tweets", "", "Authorization", "Bearer k-alice", "X-Request-Id", "forged-id")
		id := w.Header().Get("X-Request-Id")
		if !form.MatchString(id) || seen[id] {
			t.Errorf("X-Request-Id %q, want 16 new hex characters", id)
		}
		seen[id] = true
		if line := g.access.String(); !strings.Contains(line, id) || strings.Contains(line, "forged-id") {
			t.Errorf("access log %q, want the id %s and not the caller's", line, id)
		}
		if rows := loggedRows(t, g); rows[0].RequestID != id {
			t.Errorf("request log holds the id %q, want %q", rows[0].RequestID, id)
		}
	}
	for _, target := range []string{"/health", "/v1/feeds", "/feeds/no-such-feed", "/nope"} {
		if id := g.send(http.MethodGet, target, "").Header().Get("X-Request-Id"); !form.MatchString(id) {
			t.Errorf("%s: X-Request-Id %q, want an id", target, id)
		}
	}
}
