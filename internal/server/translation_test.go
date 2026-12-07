package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// TestTweetTranslationRefusesNonNumericID checks an id carrying path or column
// syntax is answered 400 before any account or upstream call is made: the zero
// Server has no pool, so reaching the read path would not return 400.
func TestTweetTranslationRefusesNonNumericID(t *testing.T) {
	for _, id := range []string{"", "12a", "1,destinationLanguage=Some(de)", "..", "-1"} {
		rctx := chi.NewRouteContext()
		rctx.URLParams.Add("id", id)
		req := httptest.NewRequest(http.MethodGet, "/v1/tweets/x/translation", nil)
		req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
		w := httptest.NewRecorder()
		(&Server{}).tweetTranslation(w, req)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "must be numeric") {
			t.Errorf("id %q: status %d body %s, want 400 must be numeric", id, w.Code, w.Body.String())
		}
	}
}
