//go:build live

package xapi

import "testing"

// TestLiveUserViewerFlags checks the parsed viewer_muting and viewer_blocking
// against x.com: it mutes and blocks the target, reads the profile after each
// step, then undoes both and checks the six flags and the account's own
// follower and following counts match the first read. It skips when the
// account has a follow edge with the target (a block would drop it) or already
// mutes or blocks it, so it never changes state it did not add. Run with:
//
//	go test -tags live -run TestLiveUserViewerFlags -count=1 -v ./internal/xapi/
func TestLiveUserViewerFlags(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	const target = "jack"

	counts := liveOwnCounts(t, c)
	before := liveViewerFlags(t, c, target)
	t.Logf("before: %v", before)
	if before[0] != "false" || before[1] != "false" || before[2] != "false" || before[4] != "false" {
		t.Skipf("account follows, is followed by, blocks or mutes %s: %v", target, before)
	}

	undoMute := liveStep(t, "Mute", func() error { return c.Mute(target) }, func() error { return c.Unmute(target) })
	if got := liveViewerFlags(t, c, target); got[4] != "true" {
		t.Errorf("after Mute: ViewerMuting = %s, want true (%v)", got[4], got)
	}
	undoBlock := liveStep(t, "Block", func() error { return c.Block(target) }, func() error { return c.Unblock(target) })
	if got := liveViewerFlags(t, c, target); got[2] != "true" {
		t.Errorf("after Block: ViewerBlocking = %s, want true (%v)", got[2], got)
	}

	undoBlock()
	undoMute()
	if after := liveViewerFlags(t, c, target); after != before {
		t.Errorf("after undo: flags %v, want %v", after, before)
	}
	if got := liveOwnCounts(t, c); got != counts {
		t.Errorf("own follower/following counts %v, want %v", got, counts)
	}
}

// liveStep runs do, registers undo as a cleanup right away so a failure later
// in the test still reverts it, and returns a function that runs undo once now.
func liveStep(t *testing.T, name string, do, undo func() error) func() {
	t.Helper()
	if err := do(); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	done := false
	run := func() {
		if done {
			return
		}
		done = true
		if err := undo(); err != nil {
			t.Errorf("undo %s: %v", name, err)
		}
	}
	t.Cleanup(run)
	return run
}

// liveViewerFlags reads the target's profile and returns its six viewer flags
// in the order following, followed_by, blocking, blocked_by, muting, can_dm.
func liveViewerFlags(t *testing.T, c *XClient, target string) [6]string {
	t.Helper()
	u, err := c.GetUser(target)
	if err != nil {
		t.Fatalf("GetUser %s: %v", target, err)
	}
	return [6]string{flagText(u.ViewerFollowing), flagText(u.ViewerFollowedBy), flagText(u.ViewerBlocking),
		flagText(u.ViewerBlockedBy), flagText(u.ViewerMuting), flagText(u.ViewerCanDM)}
}

// liveOwnCounts returns the signed-in account's follower and following counts.
func liveOwnCounts(t *testing.T, c *XClient) [2]int {
	t.Helper()
	me, err := c.Me()
	if err != nil {
		t.Fatalf("Me: %v", err)
	}
	return [2]int{me.FollowersCount, me.FriendsCount}
}
