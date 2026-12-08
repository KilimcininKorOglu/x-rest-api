package xapi

import (
	"encoding/json"
	"testing"
)

// TestParseTweetPossiblySensitive covers legacy.possibly_sensitive, the boolean
// x.com sets on a tweet's legacy block (TweetLegacy in the twitter-openapi
// schema). Measured live: TweetResultByRestId, TweetDetail, UserMedia,
// UserTweets and SearchTimeline carry it only on tweets with media or links,
// and leave it out on plain text tweets. A missing value or one that is not a
// JSON boolean must stay unknown (nil), never become false.
func TestParseTweetPossiblySensitive(t *testing.T) {
	const head = `{"__typename":"Tweet","rest_id":"1001","legacy":{"id_str":"1001","full_text":"hello"`
	cases := []struct {
		name  string
		extra string
		want  string
	}{
		{"true", `,"possibly_sensitive":true`, "true"},
		{"false", `,"possibly_sensitive":false`, "false"},
		{"missing", ``, "nil"},
		{"string", `,"possibly_sensitive":"true"`, "nil"},
		{"null", `,"possibly_sensitive":null`, "nil"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tw := parseTweet(tweetResult(t, head+c.extra+`}}`))
			if tw == nil {
				t.Fatal("parseTweet returned nil")
			}
			checkFields(t, []fieldCheck{{"PossiblySensitive", flagText(tw.PossiblySensitive), c.want}})
		})
	}
}

// TestParseTweetPossiblySensitiveNested checks a quoted tweet keeps the flag of
// its own legacy block, not the flag of the tweet that quotes it.
func TestParseTweetPossiblySensitiveNested(t *testing.T) {
	const raw = `{"__typename":"Tweet","rest_id":"2001",
	  "legacy":{"id_str":"2001","full_text":"look","possibly_sensitive":false},
	  "quoted_status_result":{"result":{"__typename":"Tweet","rest_id":"2003",
	    "legacy":{"id_str":"2003","full_text":"quoted","possibly_sensitive":true}}}}`
	tw := parseTweet(tweetResult(t, raw))
	if tw == nil || tw.Quoted == nil {
		t.Fatalf("parseTweet = %+v; want a tweet with a quoted tweet", tw)
	}
	checkFields(t, []fieldCheck{
		{"PossiblySensitive", flagText(tw.PossiblySensitive), "false"},
		{"Quoted.PossiblySensitive", flagText(tw.Quoted.PossiblySensitive), "true"},
	})
}

// TestPublicTiersPossiblySensitive checks the syndication and FxTwitter tiers
// read the flag too, so a tweet keeps it on the fallback path. Measured live:
// the syndication tweet-result carries a top-level possibly_sensitive, and
// FxTwitter carries tweet.possibly_sensitive. A non-boolean value must be
// dropped without failing the decode of the whole tweet.
func TestPublicTiersPossiblySensitive(t *testing.T) {
	cases := []struct {
		name  string
		field string
		want  string
	}{
		{"true", `,"possibly_sensitive":true`, "true"},
		{"false", `,"possibly_sensitive":false`, "false"},
		{"missing", ``, "nil"},
		{"string", `,"possibly_sensitive":"yes"`, "nil"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var st synTweet
			if err := json.Unmarshal([]byte(`{"id_str":"1001","text":"hi","user":{"screen_name":"alice"}`+c.field+`}`), &st); err != nil {
				t.Fatalf("syndication unmarshal: %v", err)
			}
			var fx fxResponse
			if err := json.Unmarshal([]byte(`{"code":200,"tweet":{"id":"1001","text":"hi","author":{"screen_name":"alice"}`+c.field+`}}`), &fx); err != nil {
				t.Fatalf("fxtwitter unmarshal: %v", err)
			}
			checkFields(t, []fieldCheck{
				{"syndication PossiblySensitive", flagText(synTweetToModel(st).PossiblySensitive), c.want},
				{"fxtwitter PossiblySensitive", flagText(fxTweetToModel(fx.Tweet).PossiblySensitive), c.want},
			})
		})
	}
}
