//go:build live

package xapi

import (
	"slices"
	"testing"
)

// pagedRead reads one paged route and returns the ids of the records.
type pagedRead func(count int, cursor string) ([]string, string, error)

// TestLiveCursorSkipsNothing checks that following next_cursor after a count
// smaller than x.com's page skips no record: x.com sent about 20 tweets and 70
// followers for a page of 7, and cutting those to 7 hid the rest of the page.
// Two calls of count 7 must give the same records, in order, as one call for
// all of them. Run with:
//
//	go test -tags live -run TestLiveCursorSkipsNothing -count=1 -v ./internal/xapi/
func TestLiveCursorSkipsNothing(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	reads := map[string]pagedRead{
		"UserTweets": func(n int, cur string) ([]string, string, error) {
			ts, next, err := c.UserTweets(liveHandle, n, cur)
			ids := make([]string, 0, len(ts))
			for _, tw := range ts {
				ids = append(ids, tw.RestID)
			}
			return ids, next, err
		},
		"Followers": func(n int, cur string) ([]string, string, error) {
			us, next, err := c.Followers(liveHandle, n, cur)
			ids := make([]string, 0, len(us))
			for _, u := range us {
				ids = append(ids, u.RestID)
			}
			return ids, next, err
		},
	}
	for name, read := range reads {
		checkCursorJoin(t, name, read)
	}
}

// checkCursorJoin reads count 7, follows the cursor once, and compares the
// joined ids with the start of one call for as many records.
func checkCursorJoin(t *testing.T, name string, read pagedRead) {
	t.Helper()
	first, next, err := read(7, "")
	if err != nil || len(first) < 7 || next == "" {
		t.Fatalf("%s first: %d ids, next %q, err %v; want at least 7 and a cursor", name, len(first), next, err)
	}
	more, _, err := read(7, next)
	if err != nil {
		t.Fatalf("%s second: %v", name, err)
	}
	got := append(first, more...)
	all, _, err := read(len(got), "")
	if err != nil {
		t.Fatalf("%s all: %v", name, err)
	}
	if len(all) < len(got) || !slices.Equal(all[:len(got)], got) {
		t.Errorf("%s: two calls gave %d ids that differ from the first %d of one call (%d ids)", name, len(got), len(got), len(all))
	}
}
