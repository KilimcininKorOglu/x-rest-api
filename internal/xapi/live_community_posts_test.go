//go:build live

package xapi

import (
	"errors"
	"testing"
)

// TestLiveCommunityPostSearch checks both products of the post search across
// every Community return parsed tweets and a cursor that reads a second page,
// and that x.com's rejection of a query with no search term is ErrBadInput.
func TestLiveCommunityPostSearch(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	for _, product := range []string{"Top", "Latest"} {
		tweets, cursor, err := c.SearchCommunityPosts("golang", product, 5, "")
		if err != nil || len(tweets) == 0 || cursor == "" {
			t.Fatalf("%s: got %d tweets, cursor %q, err %v; want tweets and a cursor", product, len(tweets), cursor, err)
		}
		checkLiveSearchTweets(t, product, tweets)
		next, _, err := c.SearchCommunityPosts("golang", product, 5, cursor)
		if err != nil || len(next) == 0 {
			t.Errorf("%s page 2: got %d tweets, err %v; want tweets", product, len(next), err)
		}
	}
	for _, q := range []string{"OR", "-"} {
		if _, _, err := c.SearchCommunityPosts(q, "Latest", 5, ""); !errors.Is(err, ErrBadInput) {
			t.Errorf("query %q: err %v; want ErrBadInput", q, err)
		}
	}
}

// checkLiveSearchTweets asserts every tweet has an id, an author and text.
func checkLiveSearchTweets(t *testing.T, label string, tweets []Tweet) {
	t.Helper()
	for _, tw := range tweets {
		if tw.RestID == "" || tw.UserScreenName == "" || tw.Text == "" {
			t.Errorf("%s: tweet %+v lacks id, author or text", label, tw)
		}
	}
}
