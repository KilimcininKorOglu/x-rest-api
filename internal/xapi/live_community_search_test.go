//go:build live

package xapi

import (
	"strings"
	"testing"
)

// TestLiveCommunitySearchAndDrafts checks the community search returns
// communities for a common keyword and the drafts read answers with the
// viewer's draft list (empty is a valid state). Run with:
//
//	go test -tags live -run TestLiveCommunitySearchAndDrafts -count=1 -v ./internal/xapi/
func TestLiveCommunitySearchAndDrafts(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)

	// A keyword search must return communities matching the keyword; with no
	// keyword x.com returns unrelated suggestions, so a dropped query fails here.
	const keyword = "photography"
	res, next, err := c.SearchCommunities(keyword, "")
	if err != nil {
		t.Fatalf("SearchCommunities: %v", err)
	}
	items := asSlice(dig(res, "data", "communities_search_slice", "items_results"))
	if !anyNameContains(items, keyword) {
		t.Errorf("SearchCommunities(%s) = %d items, none named after the keyword", keyword, len(items))
	}
	// A popular keyword has more than one page: the cursor must lead to a page
	// of other communities, not repeat the first one.
	if next == "" {
		t.Fatalf("SearchCommunities(%s) returned no next cursor", keyword)
	}
	page2, _, err := c.SearchCommunities(keyword, next)
	if err != nil {
		t.Fatalf("SearchCommunities page 2: %v", err)
	}
	items2 := asSlice(dig(page2, "data", "communities_search_slice", "items_results"))
	if len(items2) == 0 || sharesCommunity(items, items2) {
		t.Errorf("page 2 = %d items, want new communities not on page 1", len(items2))
	}

	drafts, err := c.DraftTweets()
	if err != nil {
		t.Fatalf("DraftTweets: %v", err)
	}
	if _, ok := asMap(dig(drafts, "data", "viewer", "draft_list"))["response_data"]; !ok {
		t.Errorf("DraftTweets = %v, want data.viewer.draft_list.response_data", drafts)
	}
}

func sharesCommunity(a, b []any) bool {
	seen := map[string]bool{}
	for _, it := range a {
		seen[asString(dig(asMap(it), "result", "rest_id"))] = true
	}
	for _, it := range b {
		if id := asString(dig(asMap(it), "result", "rest_id")); id != "" && seen[id] {
			return true
		}
	}
	return false
}

func anyNameContains(items []any, keyword string) bool {
	for _, it := range items {
		name := asString(dig(asMap(it), "result", "name"))
		if strings.Contains(strings.ToLower(name), keyword) {
			return true
		}
	}
	return false
}
