package xapi

import (
	"io"
	"strings"
	"testing"
	"time"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// flagText renders a viewer flag as "nil", "true" or "false", so a missing value
// and false stay distinct in a fieldCheck.
func flagText(p *bool) string {
	if p == nil {
		return "nil"
	}
	if *p {
		return "true"
	}
	return "false"
}

// viewerChecks lists the three viewer flags of tw against want, in the order
// liked, retweeted, bookmarked.
func viewerChecks(prefix string, tw *Tweet, want [3]string) []fieldCheck {
	return []fieldCheck{
		{prefix + "ViewerLiked", flagText(tw.ViewerLiked), want[0]},
		{prefix + "ViewerRetweeted", flagText(tw.ViewerRetweeted), want[1]},
		{prefix + "ViewerBookmarked", flagText(tw.ViewerBookmarked), want[2]},
	}
}

// TestParseTweetViewerFlags covers legacy.favorited, legacy.retweeted and
// legacy.bookmarked, which x.com sets per signed-in account (TweetLegacy in the
// twitter-openapi schema; measured live on Bookmarks, Likes, UserTweets,
// HomeLatestTimeline, TweetResultByRestId and TweetDetail). A missing value or
// one that is not a JSON boolean must stay unknown (nil), never become false.
func TestParseTweetViewerFlags(t *testing.T) {
	const head = `{"__typename":"Tweet","rest_id":"1001","legacy":{"id_str":"1001","full_text":"hello"`
	cases := []struct {
		name  string
		extra string
		want  [3]string
	}{
		{"all set", `,"favorited":true,"retweeted":true,"bookmarked":true`, [3]string{"true", "true", "true"}},
		{"all clear", `,"favorited":false,"retweeted":false,"bookmarked":false`, [3]string{"false", "false", "false"}},
		{"mixed", `,"favorited":true,"retweeted":false,"bookmarked":true`, [3]string{"true", "false", "true"}},
		{"missing", ``, [3]string{"nil", "nil", "nil"}},
		{"not booleans", `,"favorited":"true","retweeted":1,"bookmarked":null`, [3]string{"nil", "nil", "nil"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tw := parseTweet(tweetResult(t, head+c.extra+`}}`))
			if tw == nil {
				t.Fatal("parseTweet returned nil")
			}
			checkFields(t, viewerChecks("", tw, c.want))
		})
	}
}

// TestParseTweetViewerFlagsNested checks each nested tweet keeps the flags of its
// own legacy block. Measured live: a liked tweet quoting a tweet the account did
// not like, and the account's own retweet, whose outer and inner blocks both
// carry retweeted=true.
func TestParseTweetViewerFlagsNested(t *testing.T) {
	const raw = `{"__typename":"Tweet","rest_id":"2001",
	  "legacy":{"id_str":"2001","full_text":"RT @alice: hi","favorited":true,"retweeted":true,"bookmarked":false,
	    "retweeted_status_result":{"result":{"__typename":"Tweet","rest_id":"2002",
	      "legacy":{"id_str":"2002","full_text":"hi","favorited":true,"retweeted":true,"bookmarked":false}}}},
	  "quoted_status_result":{"result":{"__typename":"Tweet","rest_id":"2003",
	    "legacy":{"id_str":"2003","full_text":"quoted","favorited":false,"retweeted":false,"bookmarked":true}}}}`
	tw := parseTweet(tweetResult(t, raw))
	if tw == nil || tw.Retweeted == nil || tw.Quoted == nil {
		t.Fatalf("parseTweet = %+v; want a tweet with a retweeted and a quoted tweet", tw)
	}
	checks := viewerChecks("", tw, [3]string{"true", "true", "false"})
	checks = append(checks, viewerChecks("Retweeted.", tw.Retweeted, [3]string{"true", "true", "false"})...)
	checks = append(checks, viewerChecks("Quoted.", tw.Quoted, [3]string{"false", "false", "true"})...)
	checkFields(t, checks)
}

// bodyClient answers every request with one 200 reply body. Every other
// HttpClient method is left nil and must not be called.
type bodyClient struct {
	tls_client.HttpClient
	body string
}

func (b *bodyClient) Do(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(b.body))}, nil
}

// TestFetchTweetGuestDropsViewerFlags checks a guest-token read reports no
// viewer flags: a guest has no account, so the false values x.com sends mean
// unknown. It covers the nested quoted and retweeted tweets too.
func TestFetchTweetGuestDropsViewerFlags(t *testing.T) {
	const flags = `"favorited":false,"retweeted":false,"bookmarked":false`
	body := `{"data":{"tweetResult":{"result":{"__typename":"Tweet","rest_id":"3001",
	  "legacy":{"id_str":"3001","full_text":"RT @bob: hey",` + flags + `,
	    "retweeted_status_result":{"result":{"__typename":"Tweet","rest_id":"3002",
	      "legacy":{"id_str":"3002","full_text":"hey",` + flags + `}}}},
	  "quoted_status_result":{"result":{"__typename":"Tweet","rest_id":"3003",
	    "legacy":{"id_str":"3003","full_text":"quoted",` + flags + `}}}}}}}`
	sess := &Session{client: &bodyClient{body: body}, guestTok: "guest", guestExp: time.Now().Add(time.Hour)}
	tw, err := sess.FetchTweetGuest("3001")
	if err != nil {
		t.Fatalf("FetchTweetGuest: %v", err)
	}
	if tw.Retweeted == nil || tw.Quoted == nil {
		t.Fatalf("FetchTweetGuest = %+v; want a retweeted and a quoted tweet", tw)
	}
	none := [3]string{"nil", "nil", "nil"}
	checks := viewerChecks("", tw, none)
	checks = append(checks, viewerChecks("Retweeted.", tw.Retweeted, none)...)
	checks = append(checks, viewerChecks("Quoted.", tw.Quoted, none)...)
	checkFields(t, checks)
}
