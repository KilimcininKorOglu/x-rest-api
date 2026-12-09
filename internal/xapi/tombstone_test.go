package xapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"testing"
)

// The fixtures copy the TweetDetail shape measured live for withheld tweets: a
// TweetTombstone result with no rest_id, whose TextTombstone sentence ends with
// the " Learn more" link, under a "tweet-<id>" entry or a
// "conversationthread-<n>-tweet-<id>" module item. The sentences are the ones
// x.com served for a deleted and for a protected tweet.
const (
	deletedText   = "This post was deleted by the post author."
	protectedText = "You’re unable to view this post because this account owner limits who can view their posts."
)

func tombstoneResult(text any) string {
	raw, err := json.Marshal(text)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf(`{"__typename":"TweetTombstone","tombstone":{"__typename":"TextTombstone","text":{"entities":[{"fromIndex":42,"ref":{"type":"TimelineUrl","url":"https://help.x.com/rules-and-policies/notices-on-x","urlType":"ExternalUrl"},"toIndex":52}],"rtl":false,"text":%s}}}`, raw)
}

func resultItem(result string) string {
	return `{"itemType":"TimelineTweet","tweetDisplayType":"Tweet","tweet_results":{"result":` + result + `}}`
}

func resultEntry(entryID, result string) string {
	return fmt.Sprintf(`{"entryId":%q,"content":{"entryType":"TimelineTimelineItem","itemContent":%s}}`, entryID, resultItem(result))
}

func resultModuleItem(entryID, result string) string {
	return fmt.Sprintf(`{"entryId":%q,"item":{"itemContent":%s}}`, entryID, resultItem(result))
}

// tombstonePage is tweet 3 seen as the focal tweet: its parent 2 is protected
// and 2's parent 1 deleted; the reply module holds the protected reply 4 and
// bob's reply 5. The rows after them are withheld tweets that must be dropped:
// an entryId whose id is no number, a promoted entryId (id followed by a hash),
// a sentence that is no string, an empty sentence, an entryId without "tweet-",
// and a TweetUnavailable that carries a tombstone sentence.
var tombstonePage = detailPage(
	resultEntry("tweet-1", tombstoneResult(deletedText+" Learn more")),
	resultEntry("tweet-2", tombstoneResult(protectedText+" Learn more")),
	focalEntry("3", "100", "1", "Tweet"),
	moduleEntry(
		resultModuleItem("conversationthread-3-tweet-4", tombstoneResult(protectedText+" Learn more")),
		moduleTweet("5", "200", "1", "Tweet"),
		resultModuleItem("conversationthread-3-tweet-../6", tombstoneResult(protectedText)),
		resultModuleItem("conversationthread-3-promoted-tweet-7-2b26cb9d", tombstoneResult(protectedText)),
	),
	resultEntry("tweet-8", tombstoneResult(42)),
	resultEntry("tweet-9", tombstoneResult("")),
	resultEntry("11", tombstoneResult(protectedText)),
	resultEntry("tweet-10", `{"__typename":"TweetUnavailable","reason":"Protected","tombstone":{"text":{"text":"withheld"}}}`),
)

// tweetRows renders each tweet as "id:tombstone".
func tweetRows(ts []Tweet) []string {
	out := []string{}
	for _, t := range ts {
		out = append(out, t.RestID+":"+t.Tombstone)
	}
	return out
}

// TestParseDetailTweets checks a TweetDetail page keeps each withheld tweet in
// page order, with the id from its entryId and x.com's sentence without the
// link text, and drops every row named in tombstonePage.
func TestParseDetailTweets(t *testing.T) {
	want := []string{"1:" + deletedText, "2:" + protectedText, "3:", "4:" + protectedText, "5:"}
	if got := tweetRows(parseDetailTweets(decode(t, tombstonePage))); !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
}

// TestParseDetailTweetsMarksAds checks the TweetDetail parser keeps the ad mark
// the timeline parser sets, on the captured reply module that holds ads.
func TestParseDetailTweetsMarksAds(t *testing.T) {
	var ads []string
	for _, tw := range parseDetailTweets(decode(t, promotedModuleFixture)) {
		if tw.Promoted {
			ads = append(ads, tw.RestID+":"+tw.AdvertiserScreenName)
		}
	}
	if want := []string{"11:acmebrand", "12:examplestore"}; !reflect.DeepEqual(ads, want) {
		t.Errorf("ads = %q, want %q", ads, want)
	}
}

// TestTimelineTweetsSkipTombstones checks the shared timeline parser still
// drops withheld tweets, so timelines, search, CSV and RSS never get an item
// without an author.
func TestTimelineTweetsSkipTombstones(t *testing.T) {
	tweets, _ := parseTimelineTweets(decode(t, tombstonePage))
	if got, want := tweetRows(tweets), []string{"3:", "5:"}; !reflect.DeepEqual(got, want) {
		t.Errorf("rows = %q, want %q", got, want)
	}
}

// TestGetTweetKeepsTombstones checks /v1/tweets/{tweetId} lists the withheld
// ancestors and replies around the focal tweet.
func TestGetTweetKeepsTombstones(t *testing.T) {
	c := NewClientFor(&Session{client: &bodyClient{body: tombstonePage}, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
	th, err := c.GetTweet("3")
	if err != nil {
		t.Fatalf("GetTweet: %v", err)
	}
	if th.Tweet == nil || th.Tweet.RestID != "3" {
		t.Fatalf("focal = %+v, want tweet 3", th.Tweet)
	}
	want := []string{"1:" + deletedText, "2:" + protectedText, "4:" + protectedText, "5:"}
	if got := tweetRows(th.Replies); !reflect.DeepEqual(got, want) {
		t.Errorf("replies = %q, want %q", got, want)
	}
}

// focalResult renders a *FocalError as "id:reason", "" for no error, and
// "other" for any other error.
func focalResult(err error) string {
	if err == nil {
		return ""
	}
	if fe, ok := errors.AsType[*FocalError](err); ok {
		return fe.ID + ":" + fe.Reason
	}
	return "other"
}

// TestFocalMissing checks /thread and /replies refuse a focal tweet the page
// does not serve: a withheld one with x.com's sentence, a deleted or unknown
// one with no reason. /thread reads nothing more; /replies of a readable tweet
// leaves out the withheld reply, which carries no in_reply_to.
func TestFocalMissing(t *testing.T) {
	c := NewClientFor(&Session{client: &bodyClient{body: tombstonePage}, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
	for id, want := range map[string]string{"2": "2:" + protectedText, "99": "99:"} {
		p := &pageFetcher{pages: map[string]string{id + "|": tombstonePage}}
		_, err := collectSelfThread(id, p.fetch(t))
		if got := focalResult(err); got != want || len(p.calls) != 1 {
			t.Errorf("thread %s: err %q, calls %q; want %q after one call", id, got, p.calls, want)
		}
		if _, err := c.TweetReplies(id, ""); focalResult(err) != want {
			t.Errorf("replies %s: err %q, want %q", id, focalResult(err), want)
		}
	}
	replies, err := c.TweetReplies("3", "")
	if err != nil || len(replies) != 0 {
		t.Errorf("replies 3 = %q, %v; want none", tweetRows(replies), err)
	}
}

// TestGetTweetFocal checks the focal tweet is only ever the requested id: a
// withheld focal tweet is its tombstone, and an id the page does not hold (x.com
// answers a deleted or unknown id with an empty entry) gives no focal tweet,
// never another tweet of the page.
func TestGetTweetFocal(t *testing.T) {
	c := NewClientFor(&Session{client: &bodyClient{body: tombstonePage}, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
	for id, want := range map[string]string{"2": "2:" + protectedText, "99": ""} {
		th, err := c.GetTweet(id)
		if err != nil {
			t.Fatalf("GetTweet(%s): %v", id, err)
		}
		got := ""
		if th.Tweet != nil {
			got = th.Tweet.RestID + ":" + th.Tweet.Tombstone
		}
		if got != want {
			t.Errorf("GetTweet(%s) focal = %q, want %q", id, got, want)
		}
	}
}
