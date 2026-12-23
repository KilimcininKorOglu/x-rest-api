package xapi

import (
	"encoding/json"
	"testing"
)

// parsedText returns the text of a tweet x.com sent as raw.
func parsedText(t *testing.T, raw string) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("fixture: %v", err)
	}
	tw := parseTweet(m)
	if tw == nil {
		t.Fatalf("no tweet in %s", raw)
	}
	return tw.Text
}

// TestTweetTextIsWhatTheAuthorTyped checks the text is plain whatever the length
// of the tweet. x.com encodes & < > in the text of a short tweet, on GraphQL
// and on the embed endpoint, and sends the text of a long one raw.
func TestTweetTextIsWhatTheAuthorTyped(t *testing.T) {
	short := func(text string) string {
		return parsedText(t, `{"__typename":"Tweet","rest_id":"1001","legacy":{"id_str":"1001","full_text":"`+text+`"}}`)
	}
	long := func(text string) string {
		return parsedText(t, `{"__typename":"Tweet","rest_id":"1001","legacy":{"id_str":"1001","full_text":"cut"},`+
			`"note_tweet":{"note_tweet_results":{"result":{"text":"`+text+`"}}}}`)
	}
	embed := func(text string) string { return synTweetToModel(synTweet{IDStr: "1001", Text: text}).Text }

	cases := []struct {
		name      string
		read      func(string) string
		sent, typ string
	}{
		{"short", short, "Q&amp;A: 1 &lt; 2 &gt; 0", "Q&A: 1 < 2 > 0"},
		{"short, author typed an entity", short, "write &amp;lt; here", "write &lt; here"},
		{"short, no other entity is decoded", short, "?a=1&amp;copy=2 &quot;", "?a=1&copy=2 &quot;"},
		{"long", long, "Q&A: 1 < 2 > 0", "Q&A: 1 < 2 > 0"},
		{"long, author typed an entity", long, "write &lt; here", "write &lt; here"},
		{"embed", embed, "Q&amp;A: 1 &lt; 2 &gt; 0", "Q&A: 1 < 2 > 0"},
	}
	for _, c := range cases {
		if got := c.read(c.sent); got != c.typ {
			t.Errorf("%s: x.com sent %q, text %q, want %q", c.name, c.sent, got, c.typ)
		}
	}
}
