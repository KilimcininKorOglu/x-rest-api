package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSearchCommunitiesRefusesEmptyQuery checks a missing or blank q is
// answered 400 before any account or upstream call is made: the zero Server
// has no pool, so reaching the upstream path would not return 400.
func TestSearchCommunitiesRefusesEmptyQuery(t *testing.T) {
	for _, body := range []string{``, `{}`, `{"q":""}`, `{"q":"  "}`} {
		s := &Server{}
		w := httptest.NewRecorder()
		s.searchCommunities(w, bodyReq(http.MethodPost, "/v1/communities/search", body))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "q is required") {
			t.Errorf("body %q: status %d body %s, want 400 q is required", body, w.Code, w.Body.String())
		}
	}
}
