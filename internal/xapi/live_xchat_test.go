//go:build live

package xapi

import (
	"errors"
	"testing"
)

// TestLiveXChatStatus reads the XChat state of jack, who has set XChat up, of
// the live account itself, and of an id x.com has no user for. It checks the
// parser against today's reply: a user with keys counts them, and an unknown
// id is ErrUserNotFound.
func TestLiveXChatStatus(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)

	jack, err := c.XChatStatus("jack")
	if err != nil {
		t.Fatalf("XChatStatus(jack): %v", err)
	}
	if !jack.HasKeys || jack.KeyCount < 1 || jack.UserID != "12" {
		t.Errorf("jack: %+v; want user 12 with at least one key", jack)
	}

	me, err := c.Me()
	if err != nil {
		t.Fatalf("Me: %v", err)
	}
	own, err := c.XChatStatus(me.RestID)
	if err != nil {
		t.Fatalf("XChatStatus(own account): %v", err)
	}
	if own.UserID != me.RestID || own.HasKeys != (own.KeyCount > 0) {
		t.Errorf("own account: %+v; want its id and has_keys matching key_count", own)
	}

	if _, err := c.XChatStatus("9000000000000000000"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("unknown id: %v; want ErrUserNotFound", err)
	}
}
