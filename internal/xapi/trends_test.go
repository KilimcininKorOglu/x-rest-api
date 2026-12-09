package xapi

import (
	"encoding/json"
	"testing"
)

// TestParseTrends verifies parseTrends maps ExploreSidebar TimelineTrend items,
// including a promoted trend, and extracts the search query from the deeplink.
func TestParseTrends(t *testing.T) {
	const raw = `{"data":{"explore_sidebar":{"timeline":{"instructions":[{"type":"TimelineClearCache"},{"entries":[{"content":{"__typename":"TimelineTimelineModule","entryType":"TimelineTimelineModule","items":[{"entryId":"trend-x-trend-1","item":{"itemContent":{"__typename":"TimelineTrend","description":"Big Sale","itemType":"TimelineTrend","name":"Acme Widget","promoted_metadata":{"advertiser_results":{"result":{"__typename":"User","core":{"screen_name":"acmebrand"},"rest_id":"111"}},"promotedTrendQueryTerm":"Acme Widget"},"trend_metadata":{"meta_description":"Promoted by acmebrand"},"trend_url":{"url":"twitter://search/?query=Acme+Widget&src=promoted_trend_click"}}}},{"entryId":"trend-x-trend-Local Elections","item":{"itemContent":{"__typename":"TimelineTrend","itemType":"TimelineTrend","name":"Local Elections","trend_metadata":{"domain_context":"Trending in Wonderland"},"trend_url":{"url":"twitter://search/?query=%22Local+Elections%22&src=trend_click"}}}},{"entryId":"trend-x-trend-#günaydın","item":{"itemContent":{"__typename":"TimelineTrend","itemType":"TimelineTrend","name":"#günaydın","trend_metadata":{"domain_context":"Trending in Wonderland"},"trend_url":{"url":"twitter://search/?query=%23g%C3%BCnayd%C4%B1n&src=trend_click"}}}}]},"entryId":"trend-x","sortIndex":"1"},{"content":{"__typename":"TimelineTimelineCursor","cursorType":"Top","value":"DAAJAAA"},"entryId":"cursor-top-1","sortIndex":"2"}],"type":"TimelineAddEntries"}]}}}}`

	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	tr := parseTrends(m)
	if len(tr) != 3 {
		t.Fatalf("parseTrends returned %d trends, want 3", len(tr))
	}

	p, o, h := tr[0], tr[1], tr[2]
	checkFields(t, []fieldCheck{
		{"promoted Name", p.Name, "Acme Widget"},
		{"promoted Promoted", p.Promoted, true},
		{"promoted AdvertiserScreenName", p.AdvertiserScreenName, "acmebrand"},
		{"promoted MetaDescription", p.MetaDescription, "Promoted by acmebrand"},
		{"promoted Query", p.Query, "Acme Widget"},

		{"organic Name", o.Name, "Local Elections"},
		{"organic Promoted", o.Promoted, false},
		{"organic DomainContext", o.DomainContext, "Trending in Wonderland"},
		{"organic Query", o.Query, `"Local Elections"`},

		{"hashtag Name", h.Name, "#günaydın"},
		{"hashtag Query", h.Query, "#günaydın"},
	})
}

// TestAITrendID checks the story id comes only from a twitter://trending/<digits>
// deeplink, in trend_url or in trend_metadata.url: x.com links an AI story
// there and a plain trend to a search.
func TestAITrendID(t *testing.T) {
	cases := []struct{ item, want string }{
		{`{"trend_url":{"url":"twitter://trending/12"}}`, "12"},
		{`{"trend_metadata":{"url":{"url":"twitter://trending/34"}}}`, "34"},
		{`{"trend_url":{"url":"twitter://search/?query=trending/12"}}`, ""},
		{`{"trend_url":{"url":"twitter://trending/12abc"}}`, ""},
		{`{"trend_url":{"url":"twitter://trending/"}}`, ""},
		{`{"trend_url":{"url":"https://example.com/twitter://trending/12"}}`, ""},
		{`{}`, ""},
	}
	for _, tc := range cases {
		var it map[string]any
		if err := json.Unmarshal([]byte(tc.item), &it); err != nil {
			t.Fatalf("unmarshal %s: %v", tc.item, err)
		}
		if got := aiTrendID(it); got != tc.want {
			t.Errorf("aiTrendID(%s) = %q; want %q", tc.item, got, tc.want)
		}
	}
}

// TestParseExploreTrends verifies parseTrends handles the deeper ExplorePage
// nesting and extracts AI "Today's News" story trends with their social_context.
func TestParseExploreTrends(t *testing.T) {
	const raw = `{"data":{"explore_page":{"body":{"initialTimeline":{"timeline":{"timeline":{"instructions":[{"type":"TimelineClearCache"},{"entries":[{"content":{"__typename":"TimelineTimelineItem","itemContent":{"__typename":"TimelineEventSummary","event":{"rest_id":"1"},"title":"Acme Widget"}},"entryId":"eventsummary-1"},{"content":{"__typename":"TimelineTimelineModule","header":{"text":"Today's News"},"items":[{"entryId":"stories-x-trend-1","item":{"itemContent":{"__typename":"TimelineTrend","is_ai_trend":true,"name":"New Feature Ships in Popular App","social_context":{"contextType":"Facepile","text":"11 hours ago · News · 2.1K posts","type":"TimelineGeneralContext"},"trend_url":{"url":"twitter://trending/1"}}}}]},"entryId":"stories-x"},{"content":{"__typename":"TimelineTimelineItem","itemContent":{"__typename":"TimelineTrend","name":"Weather","trend_metadata":{"domain_context":"Trending in Wonderland"},"trend_url":{"url":"twitter://search/?query=Weather&src=trend_click"}}},"entryId":"trend-Weather"},{"content":{"__typename":"TimelineTimelineCursor","cursorType":"Bottom","value":"DAAB"},"entryId":"cursor-bottom-x"}],"type":"TimelineAddEntries"}]}}}}}}}`

	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	tr := parseTrends(m)
	if len(tr) != 2 {
		t.Fatalf("parseTrends returned %d trends, want 2 (event summary excluded)", len(tr))
	}

	ai, o := tr[0], tr[1]
	checkFields(t, []fieldCheck{
		{"AI IsAITrend", ai.IsAITrend, true},
		{"AI Name", ai.Name, "New Feature Ships in Popular App"},
		{"AI SocialContext", ai.SocialContext, "11 hours ago · News · 2.1K posts"},
		// The deeplink has no query=, so the query is the name.
		{"AI Query", ai.Query, "New Feature Ships in Popular App"},
		{"AI TrendID", ai.TrendID, "1"},

		{"organic Name", o.Name, "Weather"},
		{"organic IsAITrend", o.IsAITrend, false},
		{"organic Query", o.Query, "Weather"},
		{"organic TrendID", o.TrendID, ""},
	})
}
