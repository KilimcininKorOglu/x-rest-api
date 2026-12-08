package xapi

// Tier 0 of the credential-free read path: x.com's own public embed/syndication
// surface. It needs no cookie and no guest token, so it is the cheapest fallback
// and, unlike the FxTwitter reader, it keeps the query on x.com's own hosts.
// It serves a single tweet only; timelines and search are not exposed here.

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
)

const synTweetAPI = "https://cdn.syndication.twimg.com/tweet-result"

// base36Digits indexes a base-36 digit by its value.
const base36Digits = "0123456789abcdefghijklmnopqrstuvwxyz"

// synFracDigits is how many base-36 fraction digits the token carries. The
// endpoint only checks that the token matches the id, so a fixed width is enough.
const synFracDigits = 20

// syndicationToken derives the `token` query parameter the syndication endpoint
// requires for a tweet id. The value is the id scaled into a small float, written
// in base 36, with the zeros and the radix point removed.
func syndicationToken(id string) string {
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return ""
	}
	x := (float64(n) / 1e15) * math.Pi

	whole := uint64(x)
	frac := x - float64(whole)

	var b strings.Builder
	b.WriteString(base36Uint(whole))
	b.WriteByte('.')
	for range synFracDigits {
		frac *= 36
		d := int(frac)
		b.WriteByte(base36Digits[d])
		frac -= float64(d)
	}
	r := strings.NewReplacer("0", "", ".", "")
	return r.Replace(b.String())
}

// base36Uint writes n in base 36, most significant digit first.
func base36Uint(n uint64) string {
	if n == 0 {
		return "0"
	}
	var buf [16]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = base36Digits[n%36]
		n /= 36
	}
	return string(buf[i:])
}

// synTweet is the subset of the syndication tweet payload this API maps. The
// endpoint uses its own field names, not the GraphQL ones. The top-level tweet
// carries conversation_count and no reply_count or retweet_count; a nested
// quoted_tweet carries reply_count and retweet_count instead. The replied-to
// tweet (parent) is not decoded: its id is also in in_reply_to_status_id_str.
type synTweet struct {
	IDStr             string    `json:"id_str"`
	Text              string    `json:"text"`
	CreatedAt         string    `json:"created_at"`
	Lang              string    `json:"lang"`
	FavoriteCount     int       `json:"favorite_count"`
	ConversationCount int       `json:"conversation_count"`
	ReplyCount        *int      `json:"reply_count"`
	RetweetCount      int       `json:"retweet_count"`
	PossiblySensitive any       `json:"possibly_sensitive"` // any, so a non-boolean value is dropped, not a decode error
	EditControl       any       `json:"edit_control"`
	Conversation      any       `json:"conversation_control"`
	NoteTweet         any       `json:"note_tweet"` // set on a long tweet, whose text the endpoint cuts
	InReplyToStatusID string    `json:"in_reply_to_status_id_str"`
	InReplyToUserID   string    `json:"in_reply_to_user_id_str"`
	InReplyToName     string    `json:"in_reply_to_screen_name"`
	Entities          any       `json:"entities"`     // the GraphQL legacy.entities shape
	MediaDetails      any       `json:"mediaDetails"` // the GraphQL extended_entities.media shape
	Card              any       `json:"card"`         // flat {name, url, binding_values keyed by name}
	QuotedTweet       *synTweet `json:"quoted_tweet"`
	User              struct {
		IDStr      string `json:"id_str"`
		ScreenName string `json:"screen_name"`
		Name       string `json:"name"`
	} `json:"user"`
}

// FetchTweetSyndication fetches one tweet from the public syndication endpoint.
// It needs no credential of any kind.
func (s *Session) FetchTweetSyndication(id string) (*Tweet, error) {
	token := syndicationToken(id)
	if token == "" {
		return nil, fmt.Errorf("syndication: %q is not a numeric tweet id", id)
	}
	q := url.Values{"id": {id}, "token": {token}, "lang": {"en"}}
	var t synTweet
	if err := s.getPublicJSON("syndication", synTweetAPI+"?"+q.Encode(), &t); err != nil {
		return nil, err
	}
	if err := synUsable(id, t); err != nil {
		return nil, err
	}
	return synTweetToModel(t), nil
}

// synUsable reports whether a syndication reply can stand for the requested
// tweet. For a retweet id the endpoint answers with the original tweet, whose
// id differs and which carries no trace of the retweet. For a long tweet it
// cuts the text and sends only the id of the full note. Both replies are
// refused, so the public chain moves on to the guest tier.
func synUsable(id string, t synTweet) error {
	if t.IDStr == "" {
		return fmt.Errorf("syndication: tweet %s: no result", id)
	}
	if t.IDStr != id {
		return fmt.Errorf("syndication: tweet %s: reply is for tweet %s", id, t.IDStr)
	}
	if t.NoteTweet != nil {
		return fmt.Errorf("syndication: tweet %s: long text is cut", id)
	}
	return nil
}

// synTweetToModel maps a syndication payload onto the shared Tweet model. The
// top-level tweet carries no repost, quote or view counter, so those stay zero.
func synTweetToModel(t synTweet) *Tweet {
	return synTweetDepth(t, 0)
}

// synTweetDepth maps one syndication tweet, following quoted_tweet only while
// depth is below maxNestDepth, the same bound the GraphQL parser uses. Entities,
// media and the card reuse the GraphQL parsers, because the endpoint sends them
// in the GraphQL shapes.
func synTweetDepth(t synTweet, depth int) *Tweet {
	legacy := map[string]any{
		"entities":          t.Entities,
		"extended_entities": map[string]any{"media": t.MediaDetails},
	}
	tw := &Tweet{
		RestID:              t.IDStr,
		AuthorID:            t.User.IDStr,
		UserScreenName:      t.User.ScreenName,
		UserName:            t.User.Name,
		CreatedAt:           t.CreatedAt,
		Text:                t.Text,
		Lang:                t.Lang,
		LikeCount:           t.FavoriteCount,
		ReplyCount:          synReplyCount(t),
		RetweetCount:        t.RetweetCount,
		IsQuote:             t.QuotedTweet != nil,
		InReplyToTweetID:    t.InReplyToStatusID,
		InReplyToUserID:     t.InReplyToUserID,
		InReplyToScreenName: t.InReplyToName,
		Hashtags:            hashtags(legacy, "hashtags"),
		Cashtags:            hashtags(legacy, "symbols"),
		Mentions:            mentions(legacy),
		Links:               entityLinks(asMap(t.Entities)),
		Media:               parseMedia(legacy),
		Card:                parseCard(map[string]any{"legacy": asMap(t.Card)}),
		URL:                 tweetURL(t.User.ScreenName, t.IDStr),

		PossiblySensitive: optBool(t.PossiblySensitive),
		EditControl:       parseEditControl(t.EditControl),
		ReplySettings:     replySettings(t.Conversation),
	}
	if t.QuotedTweet != nil && depth < maxNestDepth {
		tw.Quoted = synTweetDepth(*t.QuotedTweet, depth+1)
	}
	return tw
}

// synReplyCount reads reply_count, which a nested tweet carries, and falls back
// to conversation_count, the only reply counter on the top-level tweet.
func synReplyCount(t synTweet) int {
	if t.ReplyCount != nil {
		return *t.ReplyCount
	}
	return t.ConversationCount
}
