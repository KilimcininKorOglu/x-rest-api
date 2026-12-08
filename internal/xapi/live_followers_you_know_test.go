//go:build live

package xapi

import "testing"

// TestLiveFollowersYouKnow checks FollowersYouKnow against a pair built at run
// time: F is a user the account follows and T a user F follows, so F follows T
// and must be listed among T's followers the account knows. Every user listed
// must be one the account follows. Run with:
//
//	go test -tags live -run TestLiveFollowersYouKnow -count=1 -v ./internal/xapi/
func TestLiveFollowersYouKnow(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	me, err := c.Me()
	if err != nil {
		t.Fatalf("Me: %v", err)
	}
	friends, _, err := c.Following(me.RestID, 5, "")
	if err != nil {
		t.Fatalf("Following(account): %v", err)
	}
	if len(friends) == 0 {
		t.Skip("the account follows nobody")
	}
	f := friends[0]
	targets, _, err := c.Following(f.RestID, 1, "")
	if err != nil {
		t.Fatalf("Following(F): %v", err)
	}
	if len(targets) == 0 {
		t.Skip("the first account followed follows nobody")
	}
	users, _, err := c.FollowersYouKnow(targets[0].RestID, 20, "")
	if err != nil {
		t.Fatalf("FollowersYouKnow: %v", err)
	}
	checkKnownFollowers(t, users, f.RestID)
}

// checkKnownFollowers asserts want is among users and every user is followed
// by the account.
func checkKnownFollowers(t *testing.T, users []XUser, want string) {
	t.Helper()
	found := false
	for _, u := range users {
		found = found || u.RestID == want
		if u.ViewerFollowing == nil || !*u.ViewerFollowing {
			t.Errorf("user %s is listed but the account does not follow it", u.RestID)
		}
	}
	if !found {
		t.Errorf("F (%s) is missing from %d followers you know", want, len(users))
	}
	t.Logf("followers you know: %d, F listed: %t", len(users), found)
}
