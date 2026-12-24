package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// wantEnvelope checks a failure has the documented form, {"error":
// {"message": ...}} as JSON, and returns the message.
func wantEnvelope(t *testing.T, label, contentType string, body []byte) string {
	t.Helper()
	var reply struct {
		Error struct{ Message string }
	}
	if err := json.Unmarshal(body, &reply); err != nil || reply.Error.Message == "" {
		t.Errorf("%s: body %q (%v), want an error message in the envelope", label, body, err)
	}
	if !strings.HasPrefix(contentType, "application/json") {
		t.Errorf("%s: content type %q, want JSON", label, contentType)
	}
	return reply.Error.Message
}

// TestUnmatchedV1RequestsUseTheEnvelope checks a path or a method /v1 does not
// have fails like every other /v1 request, and that a 405 names the methods the
// path takes (RFC 9110, section 15.5.6). Without a key the answer is the 401 of
// every route.
func TestUnmatchedV1RequestsUseTheEnvelope(t *testing.T) {
	rec := &opRecorder{t: t}
	h, s := fullRouter(t, rec)
	for _, c := range []struct {
		method, path string
		status       int
		allow        string
	}{
		{http.MethodGet, "/v1/nope", http.StatusNotFound, ""},
		{http.MethodPost, "/v1/users/alice/nope/deeper", http.StatusNotFound, ""},
		{http.MethodGet, "/v1", http.StatusNotFound, ""},
		{http.MethodGet, "/v1/me/analytics", http.StatusMethodNotAllowed, "POST"},
		{http.MethodPut, "/v1/tweets/12/like", http.StatusMethodNotAllowed, "POST, DELETE"},
		{http.MethodDelete, "/v1/feeds", http.StatusMethodNotAllowed, "GET, POST"},
	} {
		label := c.method + " " + c.path
		w := httptest.NewRecorder()
		h.ServeHTTP(w, apiReq(c.method, c.path, "Authorization", "Bearer k-read"))
		if w.Code != c.status || w.Header().Get("Allow") != c.allow {
			t.Errorf("%s: status %d Allow %q, want %d and %q", label, w.Code, w.Header().Get("Allow"), c.status, c.allow)
		}
		wantEnvelope(t, label, w.Header().Get("Content-Type"), w.Body.Bytes())

		w = httptest.NewRecorder()
		h.ServeHTTP(w, apiReq(c.method, c.path))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s without a key: status %d, want 401", label, w.Code)
		}
	}
	if len(rec.ops) != 0 {
		t.Errorf("x.com was asked for %v, want nothing", rec.ops)
	}
	assertAccountUntouched(t, s)
}

// TestFailedFeedReadUsesTheEnvelope checks a feed read that failed on the server
// has the form of every other failure and does not give its cause away.
func TestFailedFeedReadUsesTheEnvelope(t *testing.T) {
	w := httptest.NewRecorder()
	feedFailure(t.Context(), errors.New("sql: database is closed")).write(w)
	msg := wantEnvelope(t, "feed", w.Header().Get("Content-Type"), w.Body.Bytes())
	if w.Code != http.StatusInternalServerError || strings.Contains(msg, "sql") {
		t.Errorf("status %d message %q, want a 500 without the cause", w.Code, msg)
	}
}
