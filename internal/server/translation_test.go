package server

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"x-rest-api/internal/xapi"
)

// TestTranslationErrMapsMissingTweet checks a missing tweet becomes the 404
// errNotFound and other errors pass through unchanged.
func TestTranslationErrMapsMissingTweet(t *testing.T) {
	missing := fmt.Errorf("TranslateTweet 1: %w", xapi.ErrTweetNotFound)
	if got := translationErr(missing); !errors.Is(got, errNotFound) {
		t.Errorf("translationErr(missing) = %v, want errNotFound", got)
	}
	other := errors.New("upstream down")
	if got := translationErr(other); got != other {
		t.Errorf("translationErr(other) = %v, want it unchanged", got)
	}
	if got := translationErr(nil); got != nil {
		t.Errorf("translationErr(nil) = %v, want nil", got)
	}
}

// TestTweetTranslationRefusesBadLang checks a {lang} that is not a language
// code is answered 400 before any account or upstream call is made, with a
// valid id so only the lang check can refuse it.
func TestTweetTranslationRefusesBadLang(t *testing.T) {
	for _, lang := range []string{"de)", "de,feature=Some(x)", "../", "deutsch", "de_at", strings.Repeat("a", 2048)} {
		w := serveParam((*Server).tweetTranslation, "tweetId", "20", "lang", lang)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "language code") {
			t.Errorf("lang %.20q: status %d body %s, want 400 language code", lang, w.Code, w.Body.String())
		}
	}
}

// TestFailAnswersBadInputWith400 checks an xapi.ErrBadInput error (for
// example a target language x.com does not translate into) is a 400 for the
// client, not the 502 an unknown error gets.
func TestFailAnswersBadInputWith400(t *testing.T) {
	w := httptest.NewRecorder()
	fail(w, httptest.NewRequest(http.MethodGet, "/", nil), fmt.Errorf("%w: x.com does not translate into %q", xapi.ErrBadInput, "zz"))
	if w.Code != http.StatusBadRequest {
		t.Errorf("status %d, want 400", w.Code)
	}
}

// TestFailAnswersConflictWith409 checks an xapi.ErrConflict error (a write to
// a cancelled calendar event) is a 409 for the client, not the 502 an unknown
// error gets, and names x.com's reason.
func TestFailAnswersConflictWith409(t *testing.T) {
	w := httptest.NewRecorder()
	fail(w, httptest.NewRequest(http.MethodPost, "/", nil), fmt.Errorf("scheduledCallsApiCancel: %w: FailedPrecondition: event is cancelled", xapi.ErrConflict))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "event is cancelled") {
		t.Errorf("status %d body %s, want 409 naming the reason", w.Code, w.Body.String())
	}
}

// TestTweetTranslationRefusesNonNumericID checks an id carrying path or column
// syntax is answered 400 before any account or upstream call is made: the zero
// Server has no pool, so reaching the read path would not return 400.
func TestTweetTranslationRefusesNonNumericID(t *testing.T) {
	for _, h := range []func(*Server, http.ResponseWriter, *http.Request){(*Server).tweetTranslation, (*Server).tweetGrokTranslation} {
		for _, id := range []string{"", "12a", "1,destinationLanguage=Some(de)", "..", "-1"} {
			w := serveParam(h, "tweetId", id)
			if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "tweetId must be a numeric id") {
				t.Errorf("id %q: status %d body %s, want 400 tweetId must be a numeric id", id, w.Code, w.Body.String())
			}
		}
	}
}
