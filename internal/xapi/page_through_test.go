package xapi

import (
	"slices"
	"testing"
)

// fakePages answers a page fetch from a map of cursor to page and counts the
// requests. A page holds its records under "recs" and its next cursor under
// "next", which pageParse reads back.
type fakePages struct {
	pages map[string]map[string]any
	calls int
}

func (f *fakePages) fetch(cursor string) (map[string]any, error) {
	f.calls++
	return f.pages[cursor], nil
}

func page(next string, recs ...string) map[string]any {
	out := make([]any, len(recs))
	for i, r := range recs {
		out[i] = r
	}
	return map[string]any{"recs": out, "next": next}
}

func pageParse(p map[string]any) ([]string, string) {
	var recs []string
	for _, r := range asSlice(p["recs"]) {
		recs = append(recs, asString(r))
	}
	return recs, asString(p["next"])
}

func pageKey(s string) string { return s }

// TestPageThroughStopsOnARepeatedCursor checks a page whose cursor is the one
// just sent ends the run after that page and returns no cursor, instead of
// fetching the same page until count is reached.
func TestPageThroughStopsOnARepeatedCursor(t *testing.T) {
	f := &fakePages{pages: map[string]map[string]any{
		"":   page("C1", "a", "b"),
		"C1": page("C1", "c", "d"),
	}}
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 100, "", nil)
	if err != nil || f.calls != 2 || cur != "" || !slices.Equal(recs, []string{"a", "b", "c", "d"}) {
		t.Errorf("got %v, cursor %q, %d calls, err %v; want [a b c d], no cursor, 2 calls", recs, cur, f.calls, err)
	}
}

// TestPageThroughStopsOnACursorCycle checks a cursor that points back to an
// earlier page ends the run too.
func TestPageThroughStopsOnACursorCycle(t *testing.T) {
	f := &fakePages{pages: map[string]map[string]any{
		"":   page("C1", "a"),
		"C1": page("C2", "b"),
		"C2": page("C1", "c"),
	}}
	_, cur, err := pageThrough(f.fetch, pageParse, pageKey, 100, "", nil)
	if err != nil || f.calls != 3 || cur != "" {
		t.Errorf("got cursor %q, %d calls, err %v; want no cursor after 3 calls", cur, f.calls, err)
	}
}

// TestPageThroughEndsAHandPagedLoop checks a caller that sends a cursor and
// gets the same cursor back is told the data ended, so it does not ask again.
func TestPageThroughEndsAHandPagedLoop(t *testing.T) {
	f := &fakePages{pages: map[string]map[string]any{"C1": page("C1", "c")}}
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 20, "C1", nil)
	if err != nil || cur != "" || !slices.Equal(recs, []string{"c"}) {
		t.Errorf("got %v, cursor %q, err %v; want [c] and no cursor", recs, cur, err)
	}
}

// TestPageThroughKeepsAFreshCursor checks distinct cursors still page on and the
// last fresh cursor reaches the caller when count is reached.
func TestPageThroughKeepsAFreshCursor(t *testing.T) {
	f := &fakePages{pages: map[string]map[string]any{
		"":   page("C1", "a", "b"),
		"C1": page("C2", "c", "d"),
	}}
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 4, "", nil)
	if err != nil || f.calls != 2 || cur != "C2" || len(recs) != 4 {
		t.Errorf("got %v, cursor %q, %d calls, err %v; want 4 records, cursor C2, 2 calls", recs, cur, f.calls, err)
	}
}

// TestPageThroughReturnsWholePages checks a page holding more records than count
// comes back whole, with and without a start cursor: the cursor returned points
// past that page, so a cut would hide its last records from a caller that
// follows the cursor (x.com sent about 70 followers for a page of 7).
func TestPageThroughReturnsWholePages(t *testing.T) {
	for _, start := range []string{"", "C0"} {
		f := &fakePages{pages: map[string]map[string]any{start: page("C1", "a", "b", "c", "d", "e")}}
		recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 2, start, nil)
		if err != nil || f.calls != 1 || cur != "C1" || !slices.Equal(recs, []string{"a", "b", "c", "d", "e"}) {
			t.Errorf("start %q: got %v, cursor %q, %d calls, err %v; want [a b c d e], cursor C1, 1 call", start, recs, cur, f.calls, err)
		}
	}
}

// TestPageThroughEndsAfterTwoEmptyPages checks a run that stops on two empty
// pages in a row returns no cursor: past the end of a list, x.com sends an
// empty page with a fresh cursor every time (measured on Following, Followers
// and FollowersYouKnow), so a caller following that cursor would never stop.
func TestPageThroughEndsAfterTwoEmptyPages(t *testing.T) {
	f := &fakePages{pages: map[string]map[string]any{
		"":   page("C1", "a"),
		"C1": page("C2"),
		"C2": page("C3"),
	}}
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 100, "", nil)
	if err != nil || f.calls != 3 || cur != "" || !slices.Equal(recs, []string{"a"}) {
		t.Errorf("got %v, cursor %q, %d calls, err %v; want [a], no cursor, 3 calls", recs, cur, f.calls, err)
	}
}

// TestPageThroughEndsAHandPagedRunPastTheEnd checks a caller that follows
// next_cursor past the last page gets no cursor back: the call reads on past
// the first empty page and ends on the second, instead of handing back each
// fresh cursor x.com sends with an empty page.
func TestPageThroughEndsAHandPagedRunPastTheEnd(t *testing.T) {
	f := &fakePages{pages: map[string]map[string]any{
		"C1": page("C2"),
		"C2": page("C3"),
	}}
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 20, "C1", nil)
	if err != nil || f.calls != 2 || cur != "" || len(recs) != 0 {
		t.Errorf("got %v, cursor %q, %d calls, err %v; want no records, no cursor, 2 calls", recs, cur, f.calls, err)
	}
}

// TestPageThroughReadsPastOneEmptyPage checks a hand-paged call whose first page
// is empty returns the records of the next page and its cursor, since one empty
// page does not end the data.
func TestPageThroughReadsPastOneEmptyPage(t *testing.T) {
	f := &fakePages{pages: map[string]map[string]any{
		"C1": page("C2"),
		"C2": page("C3", "a"),
		"C3": page("C4", "b"),
	}}
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 20, "C1", nil)
	if err != nil || f.calls != 2 || cur != "C3" || !slices.Equal(recs, []string{"a"}) {
		t.Errorf("got %v, cursor %q, %d calls, err %v; want [a], cursor C3, 2 calls", recs, cur, f.calls, err)
	}
}

// TestPaginateAsksForWholePages checks every page asks x.com for pageSize
// records, even for a count of 1 and with a start cursor: x.com keeps a slot on
// a page for each record the account cannot see, so pages of one record came
// back empty mid-list (ListOwnerships gave 1, 1, 0, 0, 1, 1), and two empty
// pages end the paging before the list does.
func TestPaginateAsksForWholePages(t *testing.T) {
	for _, start := range []string{"", "c0"} {
		rec := &varsRecorder{t: t}
		rec.body = userTimelineFixture
		c := NewClientFor(&Session{client: rec, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
		if _, _, err := c.FollowersYouKnow("12", 1, start); err != nil {
			t.Fatalf("start %q: %v", start, err)
		}
		if len(rec.vars) != 1 || rec.vars[0]["count"] != float64(pageSize) {
			t.Errorf("start %q: sent %v; want one request with count %d", start, rec.vars, pageSize)
		}
	}
}

// Search cursors in the shape x.com sends: a shared head, then the oldest
// tweet's id inside the first 64 characters, then a page counter after them.
// At the end of results only the counter moves.
const (
	searchHead = "DAADDAABCgABGIookzxWEIQKAAIY"
	searchTail = "AAgAAgAAAAIIAAMAAAAACAAEAAAAA"
)

func searchCursor(oldest, page string) string {
	return searchHead + oldest + searchTail + page + "KAAUdkB-xCgAn"
}

// TestSearchEndsWhenOnlyThePageCounterMoves checks a search stops at the first
// page whose cursor differs from the sent one only after 64 characters, returns
// no cursor, and drops that page's records, which repeat the last page.
func TestSearchEndsWhenOnlyThePageCounterMoves(t *testing.T) {
	c1 := searchCursor("iTXt1dYhQg", "A")
	c2 := searchCursor("iTXt1dYhQg", "E")
	f := &fakePages{pages: map[string]map[string]any{
		"": page(c1, "a", "b"),
		c1: page(c2, "b"),
		c2: page(searchCursor("iTXt1dYhQg", "I")),
	}}
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 100, "", endRule("SearchTimeline"))
	if err != nil || f.calls != 2 || cur != "" || !slices.Equal(recs, []string{"a", "b"}) {
		t.Errorf("got %v, cursor %q, %d calls, err %v; want [a b], no cursor, 2 calls", recs, cur, f.calls, err)
	}
}

// TestSearchEndsAHandPagedEmptyLoop checks a caller paging a finished search by
// hand gets no cursor back, instead of a new cursor on every empty page.
func TestSearchEndsAHandPagedEmptyLoop(t *testing.T) {
	c1 := searchCursor("iTXt1dYhQg", "A")
	f := &fakePages{pages: map[string]map[string]any{c1: page(searchCursor("iTXt1dYhQg", "E"))}}
	_, cur, err := pageThrough(f.fetch, pageParse, pageKey, 20, c1, endRule("SearchTimeline"))
	if err != nil || cur != "" {
		t.Errorf("got cursor %q, err %v; want no cursor", cur, err)
	}
}

// TestSearchDropsTheRepeatedLastPage checks a hand-paged call whose page ends the
// search returns none of its records: that page repeats the last one, which the
// caller already holds from its previous call, so no dedup inside this call
// could remove them.
func TestSearchDropsTheRepeatedLastPage(t *testing.T) {
	c1 := searchCursor("iTXt1dYhQg", "A")
	f := &fakePages{pages: map[string]map[string]any{c1: page(searchCursor("iTXt1dYhQg", "E"), "a", "b")}}
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 20, c1, endRule("SearchTimeline"))
	if err != nil || cur != "" || len(recs) != 0 {
		t.Errorf("got %v, cursor %q, err %v; want no records and no cursor", recs, cur, err)
	}
}

// TestSearchPagesOnWhileTheOldestTweetMoves checks cursors that differ inside the
// first 64 characters keep a search paging.
func TestSearchPagesOnWhileTheOldestTweetMoves(t *testing.T) {
	c1 := searchCursor("dkAd_AJZQG", "A")
	c2 := searchCursor("j_cWEBoBWA", "E")
	f := &fakePages{pages: map[string]map[string]any{
		"": page(c1, "a", "b"),
		c1: page(c2, "c", "d"),
	}}
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 4, "", endRule("SearchTimeline"))
	if err != nil || f.calls != 2 || cur != c2 || len(recs) != 4 {
		t.Errorf("got %v, cursor %q, %d calls, err %v; want 4 records, cursor c2, 2 calls", recs, cur, f.calls, err)
	}
}

// TestPrefixRuleStaysOutOfOtherOps checks a timeline op keeps paging on cursors
// that share their first 64 characters, since the rule is measured on search only.
func TestPrefixRuleStaysOutOfOtherOps(t *testing.T) {
	c1 := searchCursor("iTXt1dYhQg", "A")
	c2 := searchCursor("iTXt1dYhQg", "E")
	f := &fakePages{pages: map[string]map[string]any{
		"": page(c1, "a"),
		c1: page(c2, "b"),
	}}
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 2, "", endRule("UserTweets"))
	if err != nil || cur != c2 || !slices.Equal(recs, []string{"a", "b"}) {
		t.Errorf("got %v, cursor %q, err %v; want [a b] and cursor c2", recs, cur, err)
	}
}
