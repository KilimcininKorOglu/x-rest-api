package xapi

import "fmt"

// Tweet translation. The web client's "Translate post" link reads a REST 1.1
// strato column whose path carries the tweet id; with destinationLanguage=None
// x.com translates into the request's client language (en).

const translateTweetURL = "https://x.com/i/api/1.1/strato/column/None/tweetId=%s," +
	"destinationLanguage=None,translationSource=Some(Google),feature=None,timeout=None," +
	"onlyCached=None/translation/service/translateTweet"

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
	text := asString(out["translation"])
	if text == "" {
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
