//go:build live

package xapi

import (
	"encoding/json"
	"fmt"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// TestLiveFollow verifies Follow/Unfollow without disturbing the account's real
// graph: it reads the target's initial follow state, follows, then unfollows only
// when we were not already following. Run with:
//
//	go test -tags live -run TestLiveFollow -count=1 -v ./internal/xapi/
func TestLiveFollow(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	const target = "jack"

	before, err := liveIsFollowing(c, target)
	if err != nil {
		t.Fatalf("show(before): %v", err)
	}
	t.Logf("before: following=%v", before)

	if err := c.Follow(target); err != nil {
		t.Fatalf("Follow: %v", err)
	}
	t.Log("Follow: OK")

	after, err := liveIsFollowing(c, target)
	switch {
	case err != nil:
		t.Errorf("show(after follow): %v", err)
	case !after:
		t.Error("after follow: following=false, want true")
	}

	if before {
		t.Log("was already following before the test; leaving the graph unchanged")
		return
	}
	if err := c.Unfollow(target); err != nil {
		t.Fatalf("Unfollow (cleanup): %v", err)
	}
	t.Log("Unfollow: OK (restored: not following)")
}

// liveIsFollowing reads relationship.source.following from friendships/show.json.
func liveIsFollowing(c *XClient, target string) (bool, error) {
	uid, err := c.resolveUID(target)
	if err != nil {
		return false, err
	}
	req, err := http.NewRequest(http.MethodGet,
		"https://x.com/i/api/1.1/friendships/show.json?target_id="+uid, nil)
	if err != nil {
		return false, err
	}
	req.Header = c.sess.headers(c.acct, "en", "")
	resp, err := c.sess.client.Do(req)
	if err != nil {
		return false, err
	}
	body, err := readBody(resp.Body)
	if err != nil {
		return false, err
	}
	if resp.StatusCode != http.StatusOK {
		return false, fmt.Errorf("friendships/show: status %d", resp.StatusCode)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return false, err
	}
	following, ok := dig(m, "relationship", "source", "following").(bool)
	if !ok {
		return false, fmt.Errorf("friendships/show: relationship.source.following is not a boolean")
	}
	return following, nil
}
