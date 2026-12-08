package xapi

import "testing"

// replaceTweet is one tweet entry in the shape x.com sends in a timeline.
func replaceTweet(id, handle string) string {
	return `{"entryId":"tweet-` + id + `","content":{"entryType":"TimelineTimelineItem","itemContent":{"tweet_results":{"result":{` +
		`"__typename":"Tweet","rest_id":"` + id + `","core":{"user_results":{"result":{"legacy":{"screen_name":"` + handle + `"}}}},` +
		`"legacy":{"full_text":"post ` + id + `"}}}}}}`
}

// replaceCursor is one cursor entry; the shape matches both a listed entry and
// the entry of a ReplaceEntry instruction.
func replaceCursor(entryID, kind, value string) string {
	return `{"entryId":"` + entryID + `","content":{"__typename":"TimelineTimelineCursor","cursorType":"` + kind +
		`","entryType":"TimelineTimelineCursor","value":"` + value + `"}}`
}

func searchPage(instructions string) string {
	return `{"data":{"search_by_raw_query":{"search_timeline":{"timeline":{"instructions":[` + instructions + `]}}}}}`
}

// TestReplaceEntryCarriesTheNextCursor keeps the shape of a captured second
// search page: the tweets come in TimelineAddEntries, and both cursors arrive
// only as TimelineReplaceEntry instructions with a singular entry.
func TestReplaceEntryCarriesTheNextCursor(t *testing.T) {
	page := searchPage(`{"type":"TimelineAddEntries","entries":[` + replaceTweet("20", "alice") + `,` + replaceTweet("21", "bob") + `]},` +
		`{"type":"TimelineReplaceEntry","entry_id_to_replace":"cursor-top-1","entry":` + replaceCursor("cursor-top-1", "Top", "TOP-2") + `},` +
		`{"type":"TimelineReplaceEntry","entry_id_to_replace":"cursor-bottom-0","entry":` + replaceCursor("cursor-bottom-0", "Bottom", "NEXT-3") + `}`)
	tweets, cur := parseTimelineTweets(decode(t, page))
	if len(tweets) != 2 || cur != "NEXT-3" {
		t.Errorf("got %d tweets and cursor %q; want 2 tweets and cursor NEXT-3", len(tweets), cur)
	}
}

// TestReplaceEntryReplacesTheNamedEntry checks the instruction replaces the entry
// it names by entry_id_to_replace (not by its own entryId), so a stale cursor
// that came earlier on the page does not win.
func TestReplaceEntryReplacesTheNamedEntry(t *testing.T) {
	page := searchPage(`{"type":"TimelineAddEntries","entries":[` + replaceTweet("20", "alice") + `,` +
		replaceCursor("cursor-bottom-0", "Bottom", "OLD") + `]},` +
		`{"type":"TimelineReplaceEntry","entry_id_to_replace":"cursor-bottom-0","entry":` + replaceCursor("cursor-bottom-1", "Bottom", "NEW") + `}`)
	es := entries(decode(t, page))
	if len(es) != 2 {
		t.Errorf("got %d entries, want 2 (the replacement takes the old cursor's place)", len(es))
	}
	if _, cur := parseTimelineTweets(decode(t, page)); cur != "NEW" {
		t.Errorf("cursor = %q, want NEW", cur)
	}
}

// TestReplaceEntryWithoutEntryChangesNothing checks an instruction that carries
// no entry adds nothing to the page.
func TestReplaceEntryWithoutEntryChangesNothing(t *testing.T) {
	page := searchPage(`{"type":"TimelineAddEntries","entries":[` + replaceTweet("20", "alice") + `,` +
		replaceCursor("cursor-bottom-0", "Bottom", "OLD") + `]},` +
		`{"type":"TimelineReplaceEntry","entry_id_to_replace":"cursor-bottom-0"}`)
	es := entries(decode(t, page))
	if len(es) != 2 {
		t.Errorf("got %d entries, want 2", len(es))
	}
	if _, cur := parseTimelineTweets(decode(t, page)); cur != "OLD" {
		t.Errorf("cursor = %q, want OLD", cur)
	}
}

// TestPinEntryStaysOutOfTheTimeline checks the single entry of TimelinePinEntry is
// not read as a ReplaceEntry, so a pinned tweet does not join the list.
func TestPinEntryStaysOutOfTheTimeline(t *testing.T) {
	page := `{"data":{"user":{"result":{"timeline":{"timeline":{"instructions":[` +
		`{"type":"TimelinePinEntry","entry":` + replaceTweet("5", "alice") + `},` +
		`{"type":"TimelineAddEntries","entries":[` + replaceTweet("20", "alice") + `]}]}}}}}}`
	tweets, _ := parseTimelineTweets(decode(t, page))
	if len(tweets) != 1 || tweets[0].RestID != "20" {
		t.Errorf("got %+v; want only tweet 20, without the pinned tweet", tweets)
	}
}
