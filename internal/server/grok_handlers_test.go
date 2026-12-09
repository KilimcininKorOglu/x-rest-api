package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// serveParam calls h with chi URL params given as name, value pairs. The zero
// Server has no pool, so a request that passes the checks and reaches the
// read path does not return 400.
func serveParam(h func(*Server, http.ResponseWriter, *http.Request), kv ...string) *httptest.ResponseRecorder {
	rctx := chi.NewRouteContext()
	for i := 0; i+1 < len(kv); i += 2 {
		rctx.URLParams.Add(kv[i], kv[i+1])
	}
	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()
	h(&Server{}, w, req)
	return w
}

// TestTweetTranslationRoutesApplyTheirLangRule checks each translation route
// applies its own language rule: pt-br is a valid Google code but outside
// Grok's list, zz is in neither, and de) is refused by the Google rule.
func TestTweetTranslationRoutesApplyTheirLangRule(t *testing.T) {
	cases := []struct {
		h          func(*Server, http.ResponseWriter, *http.Request)
		lang, want string
	}{
		{(*Server).tweetGrokTranslation, "pt-br", "x.com's languages"},
		{(*Server).tweetGrokTranslation, "zz", "x.com's languages"},
		{(*Server).tweetTranslation, "de)", "language code"},
		{(*Server).tweetTranslation, "deutsch", "language code"},
	}
	for _, tc := range cases {
		w := serveParam(tc.h, "tweetId", "20", "lang", tc.lang)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("lang %s: status %d body %s, want 400 %s", tc.lang, w.Code, w.Body.String(), tc.want)
		}
	}
}

// TestUserTranslationRefusesBadLang checks a bio lang outside Grok's list is
// a 400 before the handle is looked up.
func TestUserTranslationRefusesBadLang(t *testing.T) {
	for _, lang := range []string{"zz", "pt-br", "de)", "de_at", strings.Repeat("a", 2048)} {
		w := serveParam((*Server).userTranslation, "handle", "example_user", "lang", lang)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "x.com's languages") {
			t.Errorf("lang %.20q: status %d body %s, want 400 x.com's languages", lang, w.Code, w.Body.String())
		}
	}
}

// TestTweetNoteTranslationRefusesNonNumericID checks a tweet id that is not a
// number is a 400 before any account or upstream call.
func TestTweetNoteTranslationRefusesNonNumericID(t *testing.T) {
	for _, id := range []string{"", "12a", "-1", "..", "1,x"} {
		w := serveParam((*Server).tweetNoteTranslation, "tweetId", id)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "tweetId must be a numeric id") {
			t.Errorf("id %q: status %d body %s, want 400 tweetId must be a numeric id", id, w.Code, w.Body.String())
		}
	}
}

// TestBioTranslationErr checks a profile without a description becomes a 404
// that names the reason, and other errors pass through.
func TestBioTranslationErr(t *testing.T) {
	got := bioTranslationErr(xapi.ErrNoDescription)
	if !errors.Is(got, errNotFound) || notFoundText(got) != "user has no profile description" {
		t.Errorf("no description: %v (%q), want errNotFound with the reason", got, notFoundText(got))
	}
	up := &xapi.UpstreamError{Op: "GrokTranslation", Status: 500, Code: 131}
	if got := bioTranslationErr(up); got != up {
		t.Errorf("upstream: %v, want it unchanged", got)
	}
	if got := bioTranslationErr(nil); got != nil {
		t.Errorf("nil: %v, want nil", got)
	}
}

// TestNoteTranslationErr checks a missing tweet and a tweet without a shown
// note become 404s, the latter with its reason, and other errors pass through.
func TestNoteTranslationErr(t *testing.T) {
	if got := noteTranslationErr(fmt.Errorf("tweet 20: %w", xapi.ErrTweetNotFound)); !errors.Is(got, errNotFound) {
		t.Errorf("missing tweet: %v, want errNotFound", got)
	}
	got := noteTranslationErr(fmt.Errorf("tweet 20: %w", xapi.ErrNoShownNote))
	if !errors.Is(got, errNotFound) || notFoundText(got) != "tweet shows no community note" {
		t.Errorf("no note: %v (%q), want errNotFound with the reason", got, notFoundText(got))
	}
	up := &xapi.UpstreamError{Op: "GrokTranslation", Status: 500, Code: 131}
	if got := noteTranslationErr(up); got != up {
		t.Errorf("upstream: %v, want it unchanged", got)
	}
	if got := noteTranslationErr(nil); got != nil {
		t.Errorf("nil: %v, want nil", got)
	}
}
