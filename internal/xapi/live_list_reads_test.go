//go:build live

package xapi

import (
	"slices"
	"testing"
)

// TestLiveListSubscribersAndOwnerships checks the two list reads return parsed
// rows, not an empty page: a public list with subscribers and an account that
// owns public lists. Run with:
//
//	go test -tags live -run TestLiveListSubscribersAndOwnerships -count=1 -v ./internal/xapi/
func TestLiveListSubscribersAndOwnerships(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)

	subs, _, err := c.ListSubscribers(liveListIDs[len(liveListIDs)-1], 5, "")
	if err != nil {
		t.Fatalf("ListSubscribers: %v", err)
	}
	if len(subs) == 0 || subs[0].RestID == "" || subs[0].ScreenName == "" {
		t.Errorf("ListSubscribers = %d users (first %+v), want parsed users", len(subs), first(subs))
	}

	lists, _, err := c.UserLists("XDevelopers", 5, "")
	if err != nil {
		t.Fatalf("UserLists: %v", err)
	}
	if len(lists) == 0 || lists[0].ID == "" || lists[0].Name == "" {
		t.Errorf("UserLists = %d lists (first %+v), want parsed lists", len(lists), first(lists))
	}
}

// TestLiveListMemberships checks the lists jack and elonmusk are on come back
// parsed, that a small count is filled (x.com fills only part of the page size
// it is sent, and a page of 3 came back empty for elonmusk), and that following
// the cursor skips no list: two calls of count 3 give the same lists, in order,
// as one call for all of them. Run with:
//
//	go test -tags live -run TestLiveListMemberships -count=1 -v ./internal/xapi/
func TestLiveListMemberships(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	for _, h := range []string{liveHandle, "elonmusk"} {
		lists, next := liveMemberships(t, c, h, 3, "")
		more, _ := liveMemberships(t, c, h, 3, next)
		got := append(listIDs(lists), listIDs(more)...)
		all, _ := liveMemberships(t, c, h, len(got), "")
		if want := listIDs(all); len(want) < len(got) || !slices.Equal(want[:len(got)], got) {
			t.Errorf("%s: two pages gave %v, one call gave %v", h, got, want)
		}
	}
}

// liveMemberships reads ListMemberships and fails unless it gave at least n
// parsed lists and a cursor.
func liveMemberships(t *testing.T, c *XClient, h string, n int, cursor string) ([]List, string) {
	t.Helper()
	lists, next, err := c.ListMemberships(h, n, cursor)
	if err != nil {
		t.Fatalf("ListMemberships(%s, %d, %q): %v", h, n, cursor, err)
	}
	if len(lists) < n || lists[0].ID == "" || lists[0].Name == "" || next == "" {
		t.Fatalf("ListMemberships(%s, %d) = %d lists (first %+v), next %q; want %d parsed lists and a cursor", h, n, len(lists), first(lists), next, n)
	}
	return lists, next
}

func listIDs(ls []List) []string {
	ids := make([]string, 0, len(ls))
	for _, l := range ls {
		ids = append(ids, l.ID)
	}
	return ids
}

func first[T any](s []T) any {
	if len(s) == 0 {
		return nil
	}
	return s[0]
}
