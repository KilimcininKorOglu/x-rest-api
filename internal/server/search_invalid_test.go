package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// invalidSearchBody is x.com's 200 reply to a query with no search term
// (measured for "", "OR" and "-"): an emptied page and a client Validation error.
const invalidSearchBody = `{"data":{"search_by_raw_query":{"search_timeline":{}}},"errors":[{"code":214,` +
	`"extensions":{"code":214,"kind":"Validation","name":"BadRequestError","source":"Client"},"kind":"Validation",` +
	`"message":"BadRequest: SearchQueryParsingException(ERROR_EMPTY_QUERY)","name":"BadRequestError",` +
	`"path":["search_by_raw_query","search_timeline"],"source":"Client"}]}`

// TestSearchRejectedAsInvalidLocksNoAccount checks a search x.com rejects as the
// caller's mistake is a 400 that leaves the account enabled and unlocked, raw
// included. Before, it read as a refusal and cooled the account for 15 minutes.
// The request rotates (no X-Account), because only a rotating read takes a lock.
func TestSearchRejectedAsInvalidLocksNoAccount(t *testing.T) {
	for _, url := range []string{"/v1/search?q=OR", "/v1/search?q=OR&raw=true"} {
		s := rawServer(t, &opRecorder{t: t, body: invalidSearchBody})
		router := chi.NewRouter()
		for _, rt := range s.v1Routes() {
			if rt.Path == "/v1/search" {
				router.Get(rt.Path, rt.Handler)
			}
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, url, nil))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d body %s; want 400", url, w.Code, w.Body.String())
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, url)
	}
}
