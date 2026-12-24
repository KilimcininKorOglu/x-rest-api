package xapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Grok translation. The web client's Grok "Translate" button POSTs
// {content_type, id, dst_lang} to this endpoint: POST (a tweet id) and BIO (a
// user id) name the target language, COMMUNITY_NOTE (a note id) takes none and
// follows the request's client language (en). The reply is newline-delimited
// JSON: a cached translation comes as one {"result":{"text":...}} line, a new
// one as a stream of such lines whose texts join to the translation. A line
// {"error":{"code","message"}} reports a failure inside a 200 reply.
const grokTranslationURL = "https://api.x.com/2/grok/translation.json"

// grokLangs is the web client's display language list (main bundle), the set
// it sends as dst_lang. x.com does not check dst_lang itself: an unknown code
// still returns text, in some other language.
var grokLangs = map[string]bool{
	"ar": true, "ar-x-fm": true, "bg": true, "bn": true, "ca": true, "cs": true, "da": true,
	"de": true, "el": true, "en": true, "en-gb": true, "en-ss": true, "en-xx": true, "es": true,
	"fa": true, "fi": true, "fil": true, "fr": true, "gu": true, "he": true, "hi": true,
	"hr": true, "hu": true, "id": true, "it": true, "ja": true, "kn": true, "ko": true,
	"mr": true, "msa": true, "nl": true, "no": true, "pl": true, "pt": true, "ro": true,
	"ru": true, "sk": true, "sr": true, "sv": true, "ta": true, "th": true, "tr": true,
	"uk": true, "ur": true, "vi": true, "zh-cn": true, "zh-tw": true,
}

// ErrNoShownNote means the tweet shows no community note, so there is no note
// to translate.
var ErrNoShownNote = errors.New("tweet shows no community note")

// ValidGrokLang reports whether lang is one of the web client's languages.
func ValidGrokLang(lang string) bool { return grokLangs[lang] }

// GrokTranslateTweet returns Grok's translation of a tweet into lang. x.com
// sends no source language for it.
func (c *XClient) GrokTranslateTweet(id, lang string) (*Translation, error) {
	if err := grokTarget("tweet", id, lang); err != nil {
		return nil, err
	}
	text, err := c.grokTranslate(map[string]any{"content_type": "POST", "id": id, "dst_lang": lang})
	if err != nil {
		return nil, err
	}
	return &Translation{TweetID: id, DestinationLanguage: lang, TranslationSource: "Grok", Text: text}, nil
}

// ErrNoDescription means the profile has no description, so there is nothing
// to translate.
var ErrNoDescription = errors.New("user has no profile description")

// GrokTranslateBio returns Grok's translation of u's profile description into
// lang. A blank description is ErrNoDescription and sends no request: x.com
// answers some empty bios with invented text instead of an error.
func (c *XClient) GrokTranslateBio(u *XUser, lang string) (*GrokTranslation, error) {
	if u == nil {
		return nil, fmt.Errorf("%w: no user", ErrBadInput)
	}
	if err := grokTarget("user", u.RestID, lang); err != nil {
		return nil, err
	}
	if strings.TrimSpace(u.Description) == "" {
		return nil, ErrNoDescription
	}
	text, err := c.grokTranslate(map[string]any{"content_type": "BIO", "id": u.RestID, "dst_lang": lang})
	if err != nil {
		return nil, err
	}
	return &GrokTranslation{Text: text, DestinationLanguage: lang}, nil
}

// GrokTranslateNote returns Grok's English translation of the community note a
// tweet shows. The note id is read from the tweet first: x.com answers an
// unknown note id with 200 and invented text, so a caller-supplied note id is
// never sent.
func (c *XClient) GrokTranslateNote(tweetID string) (*GrokTranslation, error) {
	if !isDigits(tweetID) {
		return nil, fmt.Errorf("%w: tweet id must be numeric, got %q", ErrBadInput, tweetID)
	}
	payload, err := c.call("TweetResultByRestId", map[string]any{"tweetId": tweetID})
	if err != nil {
		return nil, err
	}
	noteID, err := shownNoteID(payload)
	if err != nil {
		return nil, fmt.Errorf("tweet %s: %w", tweetID, err)
	}
	text, err := c.grokTranslate(map[string]any{"content_type": "COMMUNITY_NOTE", "id": noteID})
	if err != nil {
		return nil, err
	}
	return &GrokTranslation{Text: text, DestinationLanguage: "en"}, nil
}

// shownNoteID returns the id of the community note a TweetResultByRestId reply
// shows: ErrTweetNotFound without a readable tweet, ErrNoShownNote without a
// numeric note id.
func shownNoteID(payload map[string]any) (string, error) {
	t := unwrapTweet(asMap(dig(payload, "data", "tweetResult", "result")))
	if asString(t["__typename"]) != "Tweet" {
		return "", ErrTweetNotFound
	}
	id := asString(dig(t, "birdwatch_pivot", "note", "rest_id"))
	if !isDigits(id) {
		return "", ErrNoShownNote
	}
	return id, nil
}

// grokTarget refuses a non-numeric id or a language outside grokLangs before a
// request is built.
func grokTarget(kind, id, lang string) error {
	if !isDigits(id) {
		return fmt.Errorf("%w: %s id must be numeric, got %q", ErrBadInput, kind, id)
	}
	if !grokLangs[lang] {
		return fmt.Errorf("%w: lang must be one of x.com's languages such as de, ja or zh-cn, got %q", ErrBadInput, lang)
	}
	return nil
}

// grokTranslate sends one translation request and joins its reply.
func (c *XClient) grokTranslate(payload map[string]any) (string, error) {
	body, err := c.callJSONRaw("GrokTranslation", grokTranslationURL, "", "application/json", payload)
	if err != nil {
		return "", err
	}
	return joinGrokReply(body)
}

// joinGrokReply joins the result.text of every line of a translation reply. A
// line that is not JSON, an error line, or an empty joined text is an error.
func joinGrokReply(body []byte) (string, error) {
	var text strings.Builder
	for line := range bytes.SplitSeq(body, []byte("\n")) {
		if line = bytes.TrimSpace(line); len(line) == 0 {
			continue
		}
		var m struct {
			Result struct {
				Text string `json:"text"`
			} `json:"result"`
			Error *struct {
				Code    int    `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(line, &m); err != nil {
			return "", fmt.Errorf("GrokTranslation: decode line: %w", err)
		}
		if m.Error != nil {
			return "", replyErrorf("GrokTranslation: x.com error %d: %s", m.Error.Code, m.Error.Message)
		}
		text.WriteString(m.Result.Text)
	}
	if text.Len() == 0 {
		return "", replyErrorf("GrokTranslation: no translation text in reply")
	}
	return text.String(), nil
}
