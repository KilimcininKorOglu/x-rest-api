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
		got, err := c.TranslateTweet(id, "")
		if !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), "must be numeric") {
			t.Errorf("id %q: err %v, want an ErrBadInput must-be-numeric refusal", id, err)
		}
		if got != nil {
			t.Errorf("id %q: got %+v, want nil", id, got)
		}
	}
}

// TestTranslateTweetRefusesBadLang checks a lang that is not a language code
// is refused before any request, for the same reason as a bad id: it is
// written into the column path.
func TestTranslateTweetRefusesBadLang(t *testing.T) {
	bad := []string{"de)", "de,feature=Some(x)", "../", "DE", "d", "deutsch", "de-", "de_at", "de-at-x", " de", strings.Repeat("a", 4096)}
	for _, lang := range bad {
		c := &XClient{}
		got, err := c.TranslateTweet("20", lang)
		if !errors.Is(err, ErrBadInput) || !strings.Contains(err.Error(), "language code") {
			t.Errorf("lang %.20q: err %v, want an ErrBadInput language-code refusal", lang, err)
		}
		if got != nil {
			t.Errorf("lang %.20q: got %+v, want nil", lang, got)
		}
	}
}

// TestValidTranslationLangAcceptsCodes checks the shapes the target language
// takes: two- or three-letter codes and a code with a region.
func TestValidTranslationLangAcceptsCodes(t *testing.T) {
	for _, lang := range []string{"de", "en", "fil", "pt-br", "zh-tw", "zh-hant"} {
		if !ValidTranslationLang(lang) {
			t.Errorf("ValidTranslationLang(%q) = false, want true", lang)
		}
	}
}

// TestTranslateURL checks the column path against the web client's builder:
// destinationLanguage is None without a target and Some(<code>) with one.
func TestTranslateURL(t *testing.T) {
	const base = "https://x.com/i/api/1.1/strato/column/None/tweetId=20,destinationLanguage="
	const tail = ",translationSource=Some(Google),feature=None,timeout=None,onlyCached=None/translation/service/translateTweet"
	cases := map[string]string{"": base + "None" + tail, "de": base + "Some(de)" + tail}
	for lang, want := range cases {
		if got := translateURL("20", lang); got != want {
			t.Errorf("translateURL(20, %q) =\n %s\nwant\n %s", lang, got, want)
		}
	}
}

// TestUnsupportedLangMapsCode34 checks the measured reply for a target x.com
// does not translate into (404, code 34) becomes ErrBadInput, while the same
// reply without a named target, and other upstream errors, stay upstream
// errors.
func TestUnsupportedLangMapsCode34(t *testing.T) {
	notFound := &UpstreamError{Op: "TranslateTweet", Status: 404, Code: 34, Msg: "Sorry, that page does not exist"}
	if err := unsupportedLang(notFound, "zz"); !errors.Is(err, ErrBadInput) {
		t.Errorf("404/34 with lang: err %v, want ErrBadInput", err)
	}
	if err := unsupportedLang(notFound, ""); err != notFound {
		t.Errorf("404/34 without lang: err %v, want the upstream error unchanged", err)
	}
	limited := &UpstreamError{Op: "TranslateTweet", Status: 429, Code: 88}
	if err := unsupportedLang(limited, "zz"); err != limited {
		t.Errorf("429 with lang: err %v, want the upstream error unchanged", err)
	}
}
