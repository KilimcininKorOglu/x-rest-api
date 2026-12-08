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
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 100, "")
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
	_, cur, err := pageThrough(f.fetch, pageParse, pageKey, 100, "")
	if err != nil || f.calls != 3 || cur != "" {
		t.Errorf("got cursor %q, %d calls, err %v; want no cursor after 3 calls", cur, f.calls, err)
	}
}

// TestPageThroughEndsAHandPagedLoop checks a caller that sends a cursor and
// gets the same cursor back is told the data ended, so it does not ask again.
func TestPageThroughEndsAHandPagedLoop(t *testing.T) {
	f := &fakePages{pages: map[string]map[string]any{"C1": page("C1", "c")}}
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 20, "C1")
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
	recs, cur, err := pageThrough(f.fetch, pageParse, pageKey, 4, "")
	if err != nil || f.calls != 2 || cur != "C2" || len(recs) != 4 {
		t.Errorf("got %v, cursor %q, %d calls, err %v; want 4 records, cursor C2, 2 calls", recs, cur, f.calls, err)
	}
}
