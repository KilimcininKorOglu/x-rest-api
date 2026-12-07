package xapi

import (
	"errors"
	"strings"
	"testing"
)

// TestParseTranslationMissingTweet checks the measured reply for a tweet id
// that does not exist (200, translationState "Missing", no translation) is
// ErrTweetNotFound, so the server can answer 404 rather than 502.
func TestParseTranslationMissingTweet(t *testing.T) {
	got, err := parseTranslation("1", map[string]any{"translationState": "Missing"})
	if !errors.Is(err, ErrTweetNotFound) {
		t.Errorf("err = %v, want ErrTweetNotFound", err)
	}
	if got != nil {
		t.Errorf("got %+v, want nil", got)
	}
}

// TestParseTranslationOtherEmptyState checks a reply without a translation
// whose state is not Missing stays a plain error, not ErrTweetNotFound.
func TestParseTranslationOtherEmptyState(t *testing.T) {
	_, err := parseTranslation("1", map[string]any{"translationState": "Failed"})
	if err == nil || errors.Is(err, ErrTweetNotFound) {
		t.Errorf("err = %v, want a non-not-found error", err)
	}
}

// TestTranslateTweetRefusesNonNumericID checks an id that is empty or carries
// path or column syntax is refused before any request: the zero XClient has no
// session, so reaching the request would panic instead of returning an error.
func TestTranslateTweetRefusesNonNumericID(t *testing.T) {
	for _, id := range []string{"", "12a", "1,destinationLanguage=Some(de)", "../1", "1/translation", "-1", "1 "} {
		c := &XClient{}
		got, err := c.TranslateTweet(id)
		if err == nil || !strings.Contains(err.Error(), "must be numeric") {
			t.Errorf("id %q: err %v, want a must-be-numeric refusal", id, err)
		}
		if got != nil {
			t.Errorf("id %q: got %+v, want nil", id, got)
		}
	}
}
