package xapi

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
)

// Tweet translation. The web client's "Translate post" link reads a REST 1.1
// strato column whose path carries the tweet id and the target language.
// destinationLanguage=None translates into the request's client language (en);
// Some(<code>) names the target, and x.com answers 404 code 34 for a code it
// does not translate into.

const translateTweetURL = "https://x.com/i/api/1.1/strato/column/None/tweetId=%s," +
	"destinationLanguage=%s,translationSource=Some(Google),feature=None,timeout=None," +
	"onlyCached=None/translation/service/translateTweet"

// ErrTweetNotFound means x.com has no tweet with the requested id: the
// translation column answers 200 with translationState "Missing".
var ErrTweetNotFound = errors.New("tweet not found")

// ErrUserNotFound means x.com has no account with the requested handle; the
// server answers it with 404 and does not cool the account down.
var ErrUserNotFound = errors.New("user not found")

// ErrBadInput marks a caller-supplied value x.com cannot act on; the server
// answers it with 400 and does not cool the account down.
var ErrBadInput = errors.New("invalid input")

// translationLang is the accepted shape of a target language: a lowercase
// two- or three-letter code with an optional region (de, fil, pt-br, zh-tw).
var translationLang = regexp.MustCompile(`^[a-z]{2,3}(-[a-z]{2,4})?$`)

// ValidTranslationLang reports whether lang has the shape of a language code.
// The code is written into the URL path, so only this shape may reach it.
func ValidTranslationLang(lang string) bool {
	return translationLang.MatchString(lang)
}

// translateURL builds the translation column URL; an empty lang keeps the
// web client's default (None), any other is sent as Some(lang).
func translateURL(id, lang string) string {
	dest := "None"
	if lang != "" {
		dest = "Some(" + lang + ")"
	}
	return fmt.Sprintf(translateTweetURL, id, dest)
}

// TranslateTweet returns a tweet's translation into lang, or into English when
// lang is empty. The id and lang go into the URL path, so a non-numeric id or a
// lang that is not a language code is refused before a request is built: a
// value such as "1,destinationLanguage=..." or "../x" would otherwise rewrite
// the column path.
func (c *XClient) TranslateTweet(id, lang string) (*Translation, error) {
	if !isDigits(id) {
		return nil, fmt.Errorf("%w: tweet id must be numeric, got %q", ErrBadInput, id)
	}
	if lang != "" && !ValidTranslationLang(lang) {
		return nil, fmt.Errorf("%w: lang must be a language code such as de or pt-br, got %q", ErrBadInput, lang)
	}
	out, err := c.callFormGet("TranslateTweet", translateURL(id, lang), nil)
	if err != nil {
		return nil, unsupportedLang(err, lang)
	}
	return parseTranslation(id, out)
}

// unsupportedLang turns x.com's 404 code 34 for a named target language into
// ErrBadInput. Left as an upstream 404 it would read as a throttle and cool
// the account down for a caller's typo.
func unsupportedLang(err error, lang string) error {
	var up *UpstreamError
	if lang != "" && errors.As(err, &up) && up.Status == http.StatusNotFound && up.Code == 34 {
		return fmt.Errorf("%w: x.com does not translate into %q", ErrBadInput, lang)
	}
	return err
}

// parseTranslation builds a Translation from the column's reply. A missing
// tweet is ErrTweetNotFound; any other reply without a translation is an error
// that names the reported state.
func parseTranslation(id string, out map[string]any) (*Translation, error) {
	text := asString(out["translation"])
	if text == "" {
		if asString(out["translationState"]) == "Missing" {
			return nil, fmt.Errorf("TranslateTweet %s: %w", id, ErrTweetNotFound)
		}
		return nil, replyErrorf("TranslateTweet: no translation in response (state %v)", out["translationState"])
	}
	return &Translation{
		TweetID:             asString(out["id_str"]),
		SourceLanguage:      asString(out["sourceLanguage"]),
		DestinationLanguage: asString(out["destinationLanguage"]),
		TranslationSource:   asString(out["translationSource"]),
		Text:                text,
	}, nil
}
