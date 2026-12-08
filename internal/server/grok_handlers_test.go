package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// serveParam calls h with one chi URL param and the raw query. The zero
// Server has no pool, so a request that passes the checks and reaches the
// read path does not return 400.
func serveParam(h func(*Server, http.ResponseWriter, *http.Request), key, val, query string) *httptest.ResponseRecorder {
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add(key, val)
	req := httptest.NewRequest(http.MethodGet, "/x?"+query, nil)
	req = req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rctx))
	w := httptest.NewRecorder()
	h(&Server{}, w, req)
	return w
}

// TestTweetTranslationRefusesUnknownSource checks ?source= other than google
// or grok is a 400 before any account or upstream call.
func TestTweetTranslationRefusesUnknownSource(t *testing.T) {
	for _, src := range []string{"bing", "grok,google", "googl", "grok)", strings.Repeat("g", 2048)} {
		w := serveParam((*Server).tweetTranslation, "id", "20", "source="+url.QueryEscape(src))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "source must be") {
			t.Errorf("source %.20q: status %d body %s, want 400 source must be", src, w.Code, w.Body.String())
		}
	}
}

// TestTweetTranslationSourcePicksLangRule checks each source applies its own
// language rule: pt-br is a valid Google code but outside Grok's list, and
// de) is refused by the Google rule.
func TestTweetTranslationSourcePicksLangRule(t *testing.T) {
	cases := []struct{ query, want string }{
		{"source=grok&lang=pt-br", "x.com's languages"},
		{"source=GROK&lang=zz", "x.com's languages"},
		{"source=google&lang=de)", "language code"},
		{"lang=de)", "language code"},
	}
	for _, tc := range cases {
		w := serveParam((*Server).tweetTranslation, "id", "20", tc.query)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s: status %d body %s, want 400 %s", tc.query, w.Code, w.Body.String(), tc.want)
		}
	}
}

// TestUserTranslationRefusesBadLang checks a bio lang outside Grok's list is
// a 400 before the handle is looked up.
func TestUserTranslationRefusesBadLang(t *testing.T) {
	for _, lang := range []string{"zz", "pt-br", "de)", "de_at", strings.Repeat("a", 2048)} {
		w := serveParam((*Server).userTranslation, "handle", "example_user", "lang="+url.QueryEscape(lang))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "x.com's languages") {
			t.Errorf("lang %.20q: status %d body %s, want 400 x.com's languages", lang, w.Code, w.Body.String())
		}
	}
}

// TestTweetNoteTranslationRefusesNonNumericID checks a tweet id that is not a
// number is a 400 before any account or upstream call.
func TestTweetNoteTranslationRefusesNonNumericID(t *testing.T) {
	for _, id := range []string{"", "12a", "-1", "..", "1,x"} {
		w := serveParam((*Server).tweetNoteTranslation, "id", id, "")
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "must be numeric") {
			t.Errorf("id %q: status %d body %s, want 400 must be numeric", id, w.Code, w.Body.String())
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
