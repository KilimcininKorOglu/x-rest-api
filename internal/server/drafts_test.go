package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestCreateDraftRefusesBadBody checks a malformed body, a missing text and a
// blank text are answered 400 before any account or upstream call is made: the
// zero Server has no store or pool, so reaching the write path would not
// return 400.
func TestCreateDraftRefusesBadBody(t *testing.T) {
	cases := map[string]string{
		`not json`:          "invalid JSON body",
		`{}`:                "missing required field text",
		`{"text": "   \n"}`: "missing required field text",
	}
	for body, want := range cases {
		s := &Server{}
		w := httptest.NewRecorder()
		s.createDraft(w, httptest.NewRequest(http.MethodPost, "/v1/me/drafts", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), want) {
			t.Errorf("body %q: status %d body %s, want 400 %q", body, w.Code, w.Body.String(), want)
		}
	}
}
