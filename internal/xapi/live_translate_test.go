//go:build live

package xapi

import "testing"

// TestLiveTranslateTweet translates one of the account's own non-English
// tweets. The expected source language is the tweet's own lang field; the
// destination is en, because the request's client language header is en.
func TestLiveTranslateTweet(t *testing.T) {
	c, _ := liveWriteClient(t)
	tw := ownForeignTweet(t, c)
	got, err := c.TranslateTweet(tw.RestID, "")
	if err != nil {
		t.Fatalf("TranslateTweet(%s): %v", tw.RestID, err)
	}
	checkTranslation(t, got, tw, "en")
}

// TestLiveTranslateTweetLang translates the same kind of tweet into German,
// the target named by ?lang=, and expects de back as the destination.
func TestLiveTranslateTweetLang(t *testing.T) {
	c, _ := liveWriteClient(t)
	tw := ownForeignTweet(t, c)
	got, err := c.TranslateTweet(tw.RestID, "de")
	if err != nil {
		t.Fatalf("TranslateTweet(%s, de): %v", tw.RestID, err)
	}
	checkTranslation(t, got, tw, "de")
}

// ownForeignTweet returns the newest of the account's latest 20 tweets whose
// language is set and is not English, or skips the test when there is none.
func ownForeignTweet(t *testing.T, c *XClient) Tweet {
	t.Helper()
	me, err := c.Me()
	if err != nil {
		t.Fatalf("Me: %v", err)
	}
	tweets, _, err := c.UserTweets(me.ScreenName, 20, "")
	if err != nil {
		t.Fatalf("UserTweets: %v", err)
	}
	for _, tw := range tweets {
		switch tw.Lang {
		case "", "en", "und", "zxx":
			continue
		}
		return tw
	}
	t.Skip("no non-English tweet among the account's latest 20")
	return Tweet{}
}

func checkTranslation(t *testing.T, got *Translation, tw Tweet, dest string) {
	t.Helper()
	if got.TweetID != tw.RestID {
		t.Errorf("tweet_id = %q, want %q", got.TweetID, tw.RestID)
	}
	if got.SourceLanguage != tw.Lang {
		t.Errorf("source_language = %q, want the tweet's lang %q", got.SourceLanguage, tw.Lang)
	}
	if got.DestinationLanguage != dest {
		t.Errorf("destination_language = %q, want %s", got.DestinationLanguage, dest)
	}
	if got.Text == "" || got.Text == tw.Text {
		t.Errorf("text = %q, want a translation that differs from the original", got.Text)
	}
}
