package store

import (
	"database/sql"
	"errors"
	"testing"
)

// feedStore makes a store with two keys, alice and bob, and one feed each.
func feedStore(t *testing.T) (s *Store, alice, bob, aliceFeed, bobFeed int64) {
	t.Helper()
	s = openTemp(t)
	var err error
	if alice, err = s.CreateAPIKey("alice", "key-alice", false, nil); err != nil {
		t.Fatal(err)
	}
	if bob, err = s.CreateAPIKey("bob", "key-bob", false, nil); err != nil {
		t.Fatal(err)
	}
	if aliceFeed, err = s.CreateFeed(alice, "hash-alice", "user", "alice", 20); err != nil {
		t.Fatal(err)
	}
	if bobFeed, err = s.CreateFeed(bob, "hash-bob", "list", "40", 20); err != nil {
		t.Fatal(err)
	}
	return s, alice, bob, aliceFeed, bobFeed
}

// TestFeedLookupNeedsAnEnabledKey checks a feed is served only while its key
// is enabled.
func TestFeedLookupNeedsAnEnabledKey(t *testing.T) {
	s, alice, _, aliceFeed, _ := feedStore(t)
	f, err := s.FeedByTokenHash("hash-alice")
	if err != nil || f.ID != aliceFeed || f.Kind != "user" || f.Target != "alice" || f.KeyName != "alice" {
		t.Fatalf("lookup: %+v, %v; want alice's user feed", f, err)
	}
	if err := s.UpdateAPIKey(alice, "alice", false, false, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FeedByTokenHash("hash-alice"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("lookup with the key disabled: %v; want sql.ErrNoRows", err)
	}
}

// TestFeedGoesWithItsKey checks deleting a key deletes its feeds and leaves
// the other keys' feeds.
func TestFeedGoesWithItsKey(t *testing.T) {
	s, _, bob, aliceFeed, _ := feedStore(t)
	if err := s.DeleteAPIKey(bob); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FeedByTokenHash("hash-bob"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("lookup after the key was deleted: %v; want sql.ErrNoRows", err)
	}
	all, err := s.ListFeeds()
	if err != nil || len(all) != 1 || all[0].ID != aliceFeed {
		t.Errorf("feeds after bob's key was deleted: %+v, %v; want only alice's", all, err)
	}
}

// TestFeedDeleteNeedsItsOwnKey checks a key lists and deletes only its own
// feeds: deleting another key's feed is refused and leaves it in place.
func TestFeedDeleteNeedsItsOwnKey(t *testing.T) {
	s, alice, bob, aliceFeed, bobFeed := feedStore(t)
	mine, err := s.FeedsForKey(alice)
	if err != nil || len(mine) != 1 || mine[0].ID != aliceFeed {
		t.Fatalf("alice's feeds: %+v, %v; want her one feed", mine, err)
	}
	if err := s.DeleteFeedForKey(bobFeed, alice); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("alice deleting bob's feed: %v; want sql.ErrNoRows", err)
	}
	if f, err := s.FeedByTokenHash("hash-bob"); err != nil || f.ID != bobFeed {
		t.Errorf("bob's feed after alice's refused delete: %+v, %v; want it kept", f, err)
	}
	if err := s.DeleteFeedForKey(bobFeed, bob); err != nil {
		t.Errorf("bob deleting his feed: %v", err)
	}
	if _, err := s.FeedByTokenHash("hash-bob"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("bob's feed after his delete: %v; want sql.ErrNoRows", err)
	}
}
