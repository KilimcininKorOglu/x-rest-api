package xapi

import (
	"slices"
	"testing"
)

// movedFieldsUserFixture follows the shape x.com serves when legacy is empty:
// the banner, pinned ids, like count, protection and verification each sit in
// their own node. The values are synthetic.
const movedFieldsUserFixture = `{
  "data": {"user": {"result": {
    "__typename": "User", "rest_id": "1001", "is_blue_verified": false,
    "legacy": {},
    "core": {"screen_name": "example", "name": "Example", "created_at": "Mon Jan 01 00:00:00 +0000 2024"},
    "banner": {"image_url": "https://example.com/banner/1001"},
    "pinned_items": {"tweet_ids_str": ["2001"]},
    "action_counts": {"favorites_count": 7},
    "privacy": {"protected": true},
    "verification": {"verified": true, "verified_type": "Business"}
  }}}
}`

// TestParseUserMovedFields checks every field x.com moved out of legacy is read
// from its new node instead of coming back empty.
func TestParseUserMovedFields(t *testing.T) {
	u := parseUserByScreenName(decode(t, movedFieldsUserFixture))
	if u == nil {
		t.Fatal("nil user")
	}
	if !slices.Equal(u.PinnedTweetIDs, []string{"2001"}) {
		t.Errorf("PinnedTweetIDs = %v, want [2001] from pinned_items", u.PinnedTweetIDs)
	}
	checkFields(t, []fieldCheck{
		{"ProfileBannerURL", u.ProfileBannerURL, "https://example.com/banner/1001"},
		{"FavouritesCount", u.FavouritesCount, 7},
		{"Protected", u.Protected, true},
		{"Verified", u.Verified, true},
		{"BlueType", u.BlueType, "Business"},
	})
}

// TestParseUserLegacyZeroLikesWins checks a real zero in legacy is kept and not
// replaced by the newer node, because zero likes is a real state.
func TestParseUserLegacyZeroLikesWins(t *testing.T) {
	result := map[string]any{
		"legacy":        map[string]any{"favourites_count": float64(0)},
		"action_counts": map[string]any{"favorites_count": float64(9)},
	}
	if got := parseUserResult(result).FavouritesCount; got != 0 {
		t.Errorf("FavouritesCount = %d, want the legacy 0", got)
	}
}
