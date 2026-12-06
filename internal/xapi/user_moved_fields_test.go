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

// TestParseUserWebsite checks the profile link is read in its expanded form
// from legacy or profile_bio entities, and as the bare t.co link from
// website.url when no entity carries it. The shapes follow x.com responses;
// the values are synthetic.
func TestParseUserWebsite(t *testing.T) {
	urlEntity := map[string]any{"url": map[string]any{"urls": []any{map[string]any{
		"url": "https://t.co/abc", "expanded_url": "https://example.com", "display_url": "example.com",
	}}}}
	want := TextLink{URL: "https://example.com", Text: "example.com", TCoURL: "https://t.co/abc"}
	cases := map[string]struct {
		result map[string]any
		want   *TextLink
	}{
		"legacy entities": {map[string]any{"legacy": map[string]any{"entities": urlEntity}}, &want},
		"profile_bio entities": {map[string]any{"legacy": map[string]any{},
			"profile_bio": map[string]any{"entities": urlEntity}}, &want},
		"website.url only": {map[string]any{"legacy": map[string]any{},
			"website": map[string]any{"url": "https://t.co/xyz"}}, &TextLink{URL: "https://t.co/xyz", TCoURL: "https://t.co/xyz"}},
		"no link": {map[string]any{"legacy": map[string]any{}, "website": map[string]any{"url": ""}}, nil},
	}
	for name, c := range cases {
		got := parseUserResult(c.result).Website
		if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
			t.Errorf("%s: Website = %+v, want %+v", name, got, c.want)
		}
	}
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
