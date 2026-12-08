//go:build live

package xapi

import (
	"encoding/json"
	"fmt"
	"io"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// TestLiveMute verifies Mute/Unmute without disturbing the account's real state:
// it reads the target's initial mute state, mutes, then unmutes only when we were
// not already muting. Run with:
//
//	go test -tags live -run TestLiveMute -count=1 -v ./internal/xapi/
func TestLiveMute(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	const target = "jack"

	before, err := liveIsMuting(c, target)
	if err != nil {
		t.Fatalf("show(before): %v", err)
	}
	t.Logf("before: muting=%v", before)

	if err := c.Mute(target); err != nil {
		t.Fatalf("Mute: %v", err)
	}
	t.Log("Mute: OK")

	after, err := liveIsMuting(c, target)
	if err != nil {
		t.Errorf("show(after mute): %v", err)
	} else if !after {
		t.Error("after mute: muting=false, want true")
	}

	if before {
		t.Log("was already muting before the test; leaving the state unchanged")
		return
	}
	if err := c.Unmute(target); err != nil {
		t.Fatalf("Unmute (cleanup): %v", err)
	}
	t.Log("Unmute: OK (restored: not muting)")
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
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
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
