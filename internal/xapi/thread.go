package xapi

import "slices"

// SelfThreadRanking is the rankingMode TweetThread reads with. x.com marks the
// root author's chain "SelfThread" and pages it with a ShowMore cursor only in
// this ranking; Recency and Likes mark the root alone.
const SelfThreadRanking = "Relevance"

// selfThreadPages caps the ShowMore continuations TweetThread follows. A
// continuation adds up to 30 chain tweets, so the cap covers about 330 tweets.
const selfThreadPages = 10

// detailItem is one tweet of a TweetDetail page with the display type x.com gave
// its timeline item. x.com marks the root author's chain with "SelfThread" when
// the root is the focal tweet; every other item carries "Tweet".
type detailItem struct {
	tweet      Tweet
	selfThread bool
}

// detailFetch reads one TweetDetail page focused on focal; a non-empty cursor
// asks for the continuation of a conversation module.
type detailFetch func(focal, cursor string) (map[string]any, error)

// TweetThread returns the self-thread tweetID belongs to: the conversation's
// root tweet and the replies its author chained under it, oldest first. tweetID
// may be any tweet of the conversation; its conversation_id names the root, which
// is then read as the focal tweet. A tweetID x.com does not serve (deleted,
// withheld, unknown) gives a *FocalError. A root without a chain gives only the
// root; a conversation whose root is missing from the page gives no tweets. Long chains
// arrive in pages of 30, followed through their ShowMore cursor up to
// selfThreadPages continuations. Every page is read with SelfThreadRanking.
func (c *XClient) TweetThread(tweetID string) ([]Tweet, error) {
	return collectSelfThread(tweetID, func(focal, cursor string) (map[string]any, error) {
		return c.call("TweetDetail", detailVars(focal, SelfThreadRanking, cursor))
	})
}

// collectSelfThread runs TweetThread over fetch.
func collectSelfThread(tweetID string, fetch detailFetch) ([]Tweet, error) {
	payload, err := fetch(tweetID, "")
	if err != nil {
		return nil, err
	}
	if err := focalCheck(parseDetailTweets(payload), tweetID); err != nil {
		return nil, err
	}
	root := conversationRoot(detailItems(payload), tweetID)
	if root != tweetID {
		if payload, err = fetch(root, ""); err != nil {
			return nil, err
		}
	}
	items := detailItems(payload)
	author := authorOf(items, root)
	if author == "" {
		return nil, nil
	}
	out := chainTweets(nil, items, root, author)
	for cursor, n := selfThreadCursor(payload), 0; cursor != "" && n < selfThreadPages; n++ {
		if payload, err = fetch(root, cursor); err != nil {
			return nil, err
		}
		out = chainTweets(out, detailItems(payload), root, author)
		cursor = nextCursor(cursor, selfThreadCursor(payload))
	}
	return out, nil
}

// nextCursor returns next, or "" when x.com sent the same cursor again.
func nextCursor(sent, next string) string {
	if next == sent {
		return ""
	}
	return next
}

// conversationRoot returns the conversation_id of the tweet id on the page, or id
// itself when the page lacks that tweet or the value is not a numeric id.
func conversationRoot(items []detailItem, id string) string {
	for _, it := range items {
		if it.tweet.RestID == id && isDigits(it.tweet.ConversationID) {
			return it.tweet.ConversationID
		}
	}
	return id
}

// authorOf returns the author id of the tweet root on the page, or "".
func authorOf(items []detailItem, root string) string {
	for _, it := range items {
		if it.tweet.RestID == root {
			return it.tweet.AuthorID
		}
	}
	return ""
}

// chainTweets appends the root and every SelfThread item that author wrote in
// the root's conversation.
func chainTweets(out []Tweet, items []detailItem, root, author string) []Tweet {
	for _, it := range items {
		t := it.tweet
		if t.RestID == root || (it.selfThread && t.AuthorID == author && t.ConversationID == root) {
			out = append(out, t)
		}
	}
	return out
}

// detailItems parses every tweet of a TweetDetail page with its display type.
func detailItems(payload map[string]any) []detailItem {
	var out []detailItem
	for _, it := range itemContents(entries(payload)) {
		if tw := parseTweet(asMap(dig(it, "tweet_results", "result"))); tw != nil {
			out = append(out, detailItem{tweet: *tw, selfThread: isSelfThreadItem(it)})
		}
	}
	return out
}

func isSelfThreadItem(it map[string]any) bool {
	return asString(it["tweetDisplayType"]) == "SelfThread"
}

// selfThreadCursor returns the ShowMore cursor of the module that holds the
// SelfThread items, or "". Other modules of the page (replies by other users)
// carry ShowMore cursors of their own, which belong to their reply chains.
func selfThreadCursor(payload map[string]any) string {
	for _, group := range itemGroups(payload) {
		if c := showMoreIn(group); c != "" && slices.ContainsFunc(group, isSelfThreadItem) {
			return c
		}
	}
	return ""
}

// itemGroups returns the itemContents of each module on a page: the items of
// every entry, and the moduleItems a continuation adds to one module.
func itemGroups(payload map[string]any) [][]map[string]any {
	var out [][]map[string]any
	for _, ins := range instructions(payload) {
		m := asMap(ins)
		if mi := asSlice(m["moduleItems"]); len(mi) > 0 {
			out = append(out, itemContents(mi))
		}
		for _, e := range asSlice(m["entries"]) {
			out = append(out, itemContents([]any{e}))
		}
	}
	return out
}

func showMoreIn(group []map[string]any) string {
	for _, it := range group {
		if asString(it["cursorType"]) == "ShowMore" {
			return asString(it["value"])
		}
	}
	return ""
}
