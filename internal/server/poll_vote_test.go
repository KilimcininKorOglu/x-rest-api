package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
