package xapi

import (
	"errors"
	"fmt"
)

// Tweet translation. The web client's "Translate post" link reads a REST 1.1
// strato column whose path carries the tweet id; with destinationLanguage=None
// x.com translates into the request's client language (en).

const translateTweetURL = "https://x.com/i/api/1.1/strato/column/None/tweetId=%s," +
	"destinationLanguage=None,translationSource=Some(Google),feature=None,timeout=None," +
	"onlyCached=None/translation/service/translateTweet"

// ErrTweetNotFound means x.com has no tweet with the requested id: the
// translation column answers 200 with translationState "Missing".
var ErrTweetNotFound = errors.New("tweet not found")

// TranslateTweet returns a tweet's translation. The id goes into the URL path,
// so anything but a numeric id is refused before a request is built: a value
// such as "1,destinationLanguage=..." or "../x" would otherwise rewrite the
// column path.
func (c *XClient) TranslateTweet(id string) (*Translation, error) {
	if !isDigits(id) {
		return nil, fmt.Errorf("TranslateTweet: tweet id must be numeric, got %q", id)
	}
	out, err := c.callFormGet("TranslateTweet", fmt.Sprintf(translateTweetURL, id), nil)
	if err != nil {
		return nil, err
	}
	return parseTranslation(id, out)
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
		return nil, fmt.Errorf("TranslateTweet: no translation in response (state %v)", out["translationState"])
	}
	return &Translation{
		TweetID:             asString(out["id_str"]),
		SourceLanguage:      asString(out["sourceLanguage"]),
		DestinationLanguage: asString(out["destinationLanguage"]),
		TranslationSource:   asString(out["translationSource"]),
		Text:                text,
	}, nil
}
