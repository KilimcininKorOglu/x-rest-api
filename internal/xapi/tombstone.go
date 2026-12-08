package xapi

import (
	"fmt"
	"strings"
)

// FocalError reports a TweetDetail page without a readable focal tweet. Reason
// is the sentence x.com shows for a withheld tweet; it is empty for a deleted or
// unknown id, because x.com answers both with the same empty entry.
type FocalError struct{ ID, Reason string }

func (e *FocalError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("tweet %s: %s", e.ID, e.Reason)
	}
	return fmt.Sprintf("tweet %s: not found", e.ID)
}

// focalCheck returns a *FocalError unless tweets, parsed by parseDetailTweets,
// hold a readable tweet with the given id.
func focalCheck(tweets []Tweet, id string) error {
	for _, t := range tweets {
		if t.RestID != id {
			continue
		}
		if t.Tombstone != "" {
			return &FocalError{ID: id, Reason: t.Tombstone}
		}
		return nil
	}
	return &FocalError{ID: id}
}

// tombstoneLink is the link text x.com appends to a tombstone sentence. Requests
// pin the client language to English, so the suffix is always this one.
const tombstoneLink = " Learn more"

// parseDetailTweets returns the tweets of one TweetDetail page in page order.
// x.com sends a tweet it withholds (deleted, or from an account that limits who
// sees its posts) as a TweetTombstone with no id of its own; it is kept with the
// id from its entryId and the sentence x.com shows in its place.
func parseDetailTweets(payload map[string]any) []Tweet {
	var out []Tweet
	for _, it := range entryItems(entries(payload)) {
		result := asMap(dig(it.content, "tweet_results", "result"))
		if tw := parseTweet(result); tw != nil {
			markPromoted(tw, it.content)
			out = append(out, *tw)
		} else if tw := tombstoneTweet(it.id, result); tw != nil {
			out = append(out, *tw)
		}
	}
	return out
}

// tombstoneTweet builds the stand-in for a withheld tweet: its id is the digits
// after the last "tweet-" of the entryId (tweet-<id>, or
// conversationthread-<n>-tweet-<id> inside a module). It returns nil when the
// node is no tombstone, carries no sentence, or the entryId names no tweet id.
func tombstoneTweet(entryID string, result map[string]any) *Tweet {
	if asString(result["__typename"]) != "TweetTombstone" {
		return nil
	}
	text := strings.TrimSuffix(asString(dig(result, "tombstone", "text", "text")), tombstoneLink)
	_, id, _ := strings.CutLast(entryID, "tweet-") // no "tweet-" leaves id empty
	if text == "" || !isDigits(id) {
		return nil
	}
	return &Tweet{RestID: id, Tombstone: text}
}
