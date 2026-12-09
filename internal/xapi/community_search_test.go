package xapi

import (
	"errors"
	"testing"
)

// TestCommunityPostSearchOp checks each product reaches the op the x.com web
// client calls for it (fetchGlobalCommunitiesPostSearch for Top,
// fetchGlobalCommunitiesLatestPostSearch for Latest), "" is Latest, and every
// other product is refused.
func TestCommunityPostSearchOp(t *testing.T) {
	cases := map[string]string{
		"":       "GlobalCommunitiesLatestPostSearchTimeline",
		"Latest": "GlobalCommunitiesLatestPostSearchTimeline",
		"Top":    "GlobalCommunitiesPostSearchTimeline",
		"top":    "",
		"Media":  "",
		"People": "",
	}
	for product, want := range cases {
		op, ok := CommunityPostSearchOp(product)
		if op != want || ok != (want != "") {
			t.Errorf("product %q: got %q, %v; want %q, %v", product, op, ok, want, want != "")
		}
	}
}

// TestSearchCommunityPostsRefusesUnknownProduct checks a product other than Top
// or Latest is a caller error returned before any request: the client has no
// session, so a request would panic.
func TestSearchCommunityPostsRefusesUnknownProduct(t *testing.T) {
	tweets, cursor, err := (&XClient{}).SearchCommunityPosts("golang", "Media", 1, "")
	if !errors.Is(err, ErrBadInput) || tweets != nil || cursor != "" {
		t.Errorf("got %v, %q, %v; want ErrBadInput and nothing else", tweets, cursor, err)
	}
}
