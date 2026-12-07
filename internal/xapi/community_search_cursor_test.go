package xapi

import (
	"encoding/json"
	"testing"
)

// TestCommunitySearchCursor checks the next page cursor comes from
// data.communities_search_slice.slice_info.next_cursor, the field a live
// CommunitiesSearchQuery reply carries, and that a last page (empty slice_info)
// or a reply without the slice yields no cursor, so paging stops there.
func TestCommunitySearchCursor(t *testing.T) {
	cases := []struct{ name, raw, want string }{
		{"next page", `{"data":{"communities_search_slice":{"items_results":[{"id":"x"}],` +
			`"slice_info":{"next_cursor":"CURSOR-2"}}}}`, "CURSOR-2"},
		{"last page", `{"data":{"communities_search_slice":{"items_results":[],"slice_info":{}}}}`, ""},
		{"error reply", `{"errors":[{"code":326,"message":"locked"}]}`, ""},
	}
	for _, tc := range cases {
		var payload map[string]any
		if err := json.Unmarshal([]byte(tc.raw), &payload); err != nil {
			t.Fatalf("%s: unmarshal: %v", tc.name, err)
		}
		if got := communitySearchCursor(payload); got != tc.want {
			t.Errorf("%s: communitySearchCursor = %q, want %q", tc.name, got, tc.want)
		}
	}
}
