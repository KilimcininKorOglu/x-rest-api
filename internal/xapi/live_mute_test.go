//go:build live

package xapi

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	http "github.com/bogdanfinn/fhttp"
)

// TestLiveMute verifies Mute/Unmute and the MutedAccounts list without
// disturbing the account's real state: it reads the target's initial mute
// state, mutes, and unmutes only when we were not already muting. When the
// target starts unmuted, the list must lack it before the mute and hold it
// after. Run with:
//
//	go test -tags live -run TestLiveMute -count=1 -v ./internal/xapi/
func TestLiveMute(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	const target = "jack"
	uid, err := c.resolveUID(target)
	if err != nil {
		t.Fatalf("resolve %s: %v", target, err)
	}

	before, err := liveIsMuting(c, target)
	if err != nil {
		t.Fatalf("show(before): %v", err)
	}
	t.Logf("before: muting=%v", before)
	if !before {
		liveExpectMuted(t, c, uid, false)
	}

	if err := c.Mute(target); err != nil {
		t.Fatalf("Mute: %v", err)
	}
	if before {
		t.Log("was already muting before the test; leaving the state unchanged")
	} else {
		t.Cleanup(func() {
			if err := c.Unmute(target); err != nil {
				t.Errorf("Unmute (cleanup): %v", err)
			}
		})
	}

	after, err := liveIsMuting(c, target)
	if err != nil {
		t.Errorf("show(after mute): %v", err)
	} else if !after {
		t.Error("after mute: muting=false, want true")
	}
	liveExpectMuted(t, c, uid, true)
}

// liveExpectMuted reads MutedAccounts until uid's presence matches want, at
// most three times, because the list can lag behind a mute.
func liveExpectMuted(t *testing.T, c *XClient, uid string, want bool) {
	t.Helper()
	var got bool
	for attempt := range 3 {
		if attempt > 0 {
			time.Sleep(2 * time.Second)
		}
		users, _, err := c.MutedAccounts(200, "")
		if err != nil {
			t.Fatalf("MutedAccounts: %v", err)
		}
		got = slices.ContainsFunc(users, func(u XUser) bool { return u.RestID == uid })
		if got == want {
			t.Logf("MutedAccounts: %d users, target listed=%v", len(users), got)
			return
		}
	}
	t.Errorf("MutedAccounts lists the target: %v, want %v", got, want)
}

// liveIsMuting reads relationship.source.muting from friendships/show.json.
func liveIsMuting(c *XClient, target string) (bool, error) {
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
	muting, ok := dig(m, "relationship", "source", "muting").(bool)
	if !ok {
		return false, fmt.Errorf("friendships/show: relationship.source.muting is not a boolean")
	}
	return muting, nil
}
