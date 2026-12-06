//go:build live

package xapi

import "testing"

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

func first[T any](s []T) any {
	if len(s) == 0 {
		return nil
	}
	return s[0]
}
