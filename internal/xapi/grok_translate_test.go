package xapi

import (
	"errors"
	"strings"
	"testing"
)

// TestJoinGrokReply checks the measured reply shapes of the Grok translation
// endpoint: a cached translation is one {"result":{"text":...}} line, a new
// one a stream of lines whose texts join in order.
func TestJoinGrokReply(t *testing.T) {
	cases := map[string]string{
		"cached": `{"result":{"content_type":"POST","text":"Hallo Welt","entities":[]}}`,
		"stream": `{"result":{"content_type":"POST","text":"Hal"}}` + "\n" +
			`{"result":{"content_type":"POST","text":"lo"}}` + "\n\n" +
			`{"result":{"content_type":"POST","text":" Welt"}}` + "\n",
		"note": `{"result":{"content_type":"COMMUNITY_NOTE","text":"Hallo Welt","rich_text_entities":[]}}`,
	}
	for name, body := range cases {
		got, err := joinGrokReply([]byte(body))
		if err != nil || got != "Hallo Welt" {
			t.Errorf("%s: got %q, %v, want \"Hallo Welt\"", name, got, err)
		}
	}
}

// TestJoinGrokReplyRefuses checks a reply that carries no whole translation is
// an error, never a partial or empty text: the measured error line of an empty
// bio (code 60), a stream that ends in an error line, a line that is not JSON,
// and replies without text.
func TestJoinGrokReplyRefuses(t *testing.T) {
	cases := map[string]string{
		"error line":   `{"error":{"code":60,"message":"No text found in the response"}}`,
		"error at end": `{"result":{"text":"Hal"}}` + "\n" + `{"error":{"code":131,"message":"Internal error"}}`,
		"not json":     `{"result":{"text":"Hal"}}` + "\n" + `<html>`,
		"empty body":   "",
		"no text":      `{"result":{"content_type":"POST","text":""}}`,
		"text number":  `{"result":{"text":7}}`,
	}
	for name, body := range cases {
		if got, err := joinGrokReply([]byte(body)); err == nil || got != "" {
			t.Errorf("%s: got %q, %v, want an error and no text", name, got, err)
		}
	}
}

// TestJoinGrokReplyNamesErrorCode checks the error line's code and message
// reach the caller, so a 502 says what x.com reported.
func TestJoinGrokReplyNamesErrorCode(t *testing.T) {
	_, err := joinGrokReply([]byte(`{"error":{"code":60,"message":"No text found in the response"}}`))
	if err == nil || !strings.Contains(err.Error(), "60") || !strings.Contains(err.Error(), "No text found") {
		t.Errorf("err = %v, want code 60 and its message", err)
	}
}

// webLanguages is the web client's display language list in the main bundle,
// the set it sends as dst_lang.
var webLanguages = []string{
	"ar", "ar-x-fm", "bg", "bn", "ca", "cs", "da", "de", "el", "en", "en-gb", "en-ss",
	"en-xx", "es", "fa", "fi", "fil", "fr", "gu", "he", "hi", "hr", "hu", "id", "it",
	"ja", "kn", "ko", "mr", "msa", "nl", "no", "pl", "pt", "ro", "ru", "sk", "sr", "sv",
	"ta", "th", "tr", "uk", "ur", "vi", "zh-cn", "zh-tw",
}

// TestValidGrokLangAcceptsWebLanguages checks every code of the web client's
// list is accepted.
func TestValidGrokLangAcceptsWebLanguages(t *testing.T) {
	for _, lang := range webLanguages {
		if !ValidGrokLang(lang) {
			t.Errorf("ValidGrokLang(%q) = false, want true", lang)
		}
	}
}

// grokBadLangs are codes outside the web client's list: zz (measured to return
// text in another language), pt-br (outside the list by decision), case and
// syntax variants, and an oversized value.
var grokBadLangs = []string{"zz", "pt-br", "", "DE", "de)", " de", "de,x", "../", "zh_cn", strings.Repeat("a", 4096)}

// TestGrokTranslateRefusesBadLang checks a lang outside the list is refused
// before any request: the zero XClient has no session, so reaching the
// request would panic instead of returning an error.
func TestGrokTranslateRefusesBadLang(t *testing.T) {
	c := &XClient{}
	for _, lang := range grokBadLangs {
		if got, err := c.GrokTranslateTweet("20", lang); !errors.Is(err, ErrBadInput) || got != nil {
			t.Errorf("tweet lang %.20q: got %+v, %v, want an ErrBadInput refusal", lang, got, err)
		}
		if got, err := c.GrokTranslateBio(&XUser{RestID: "12", Description: "Hello"}, lang); !errors.Is(err, ErrBadInput) || got != nil {
			t.Errorf("bio lang %.20q: got %+v, %v, want an ErrBadInput refusal", lang, got, err)
		}
	}
}

// TestGrokTranslateRefusesNonNumericID checks an id that is not a number is
// refused before any request, for each kind.
func TestGrokTranslateRefusesNonNumericID(t *testing.T) {
	c := &XClient{}
	for _, id := range []string{"", "12a", "-1", "1 ", "../1", "1e3", strings.Repeat("1", 30) + "x"} {
		if got, err := c.GrokTranslateTweet(id, "de"); !errors.Is(err, ErrBadInput) || got != nil {
			t.Errorf("tweet id %q: got %+v, %v, want an ErrBadInput refusal", id, got, err)
		}
		if got, err := c.GrokTranslateBio(&XUser{RestID: id, Description: "Hello"}, "de"); !errors.Is(err, ErrBadInput) || got != nil {
			t.Errorf("bio id %q: got %+v, %v, want an ErrBadInput refusal", id, got, err)
		}
		if got, err := c.GrokTranslateNote(id); !errors.Is(err, ErrBadInput) || got != nil {
			t.Errorf("note tweet id %q: got %+v, %v, want an ErrBadInput refusal", id, got, err)
		}
	}
}

// TestGrokTranslateBioRefusesBlankDescription checks a profile without a
// description is ErrNoDescription before any request (x.com was measured to
// answer an empty bio with invented English text), and a nil user is
// ErrBadInput. The zero XClient would panic on a request.
func TestGrokTranslateBioRefusesBlankDescription(t *testing.T) {
	c := &XClient{}
	for _, desc := range []string{"", " ", "\n\t "} {
		got, err := c.GrokTranslateBio(&XUser{RestID: "12", Description: desc}, "en")
		if !errors.Is(err, ErrNoDescription) || got != nil {
			t.Errorf("description %q: got %+v, %v, want ErrNoDescription", desc, got, err)
		}
	}
	if got, err := c.GrokTranslateBio(nil, "en"); !errors.Is(err, ErrBadInput) || got != nil {
		t.Errorf("nil user: got %+v, %v, want an ErrBadInput refusal", got, err)
	}
}

// noteTweet is a TweetResultByRestId reply whose tweet shows the note.
func noteTweet(typename string, note map[string]any) map[string]any {
	tweet := map[string]any{"__typename": "Tweet", "rest_id": "20"}
	if note != nil {
		tweet["birdwatch_pivot"] = map[string]any{"note": note}
	}
	result := tweet
	if typename == "TweetWithVisibilityResults" {
		result = map[string]any{"__typename": typename, "tweet": tweet}
	}
	return map[string]any{"data": map[string]any{"tweetResult": map[string]any{"result": result}}}
}

// TestShownNoteID checks the note id is read from the tweet's birdwatch_pivot,
// also under the visibility wrapper.
func TestShownNoteID(t *testing.T) {
	for _, typename := range []string{"Tweet", "TweetWithVisibilityResults"} {
		got, err := shownNoteID(noteTweet(typename, map[string]any{"rest_id": "1500"}))
		if err != nil || got != "1500" {
			t.Errorf("%s: got %q, %v, want 1500", typename, got, err)
		}
	}
}

// TestShownNoteIDRefuses checks a tweet without a usable note id is
// ErrNoShownNote and a reply without a readable tweet is ErrTweetNotFound, so
// no invented note id is ever sent.
func TestShownNoteIDRefuses(t *testing.T) {
	tombstone := map[string]any{"data": map[string]any{"tweetResult": map[string]any{
		"result": map[string]any{"__typename": "TweetTombstone"}}}}
	cases := []struct {
		name    string
		payload map[string]any
		want    error
	}{
		{"no note", noteTweet("Tweet", nil), ErrNoShownNote},
		{"empty note id", noteTweet("Tweet", map[string]any{"rest_id": ""}), ErrNoShownNote},
		{"note id not numeric", noteTweet("Tweet", map[string]any{"rest_id": "1500,x"}), ErrNoShownNote},
		{"note id number", noteTweet("Tweet", map[string]any{"rest_id": 1500}), ErrNoShownNote},
		{"tombstone", tombstone, ErrTweetNotFound},
		{"empty reply", map[string]any{"data": map[string]any{}}, ErrTweetNotFound},
	}
	for _, tc := range cases {
		if got, err := shownNoteID(tc.payload); !errors.Is(err, tc.want) || got != "" {
			t.Errorf("%s: got %q, %v, want %v", tc.name, got, err, tc.want)
		}
	}
}
