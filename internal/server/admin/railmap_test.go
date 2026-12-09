package admin

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	"x-rest-api/internal/store"
)

// TestOpFamily pins the family of operations whose names hold words of
// several families. Each expected family was chosen by hand from what the
// operation is about, not from the function's output.
func TestOpFamily(t *testing.T) {
	cases := map[string]string{
		"SearchTimeline":                "search",
		"CommunitiesSearchQuery":        "search",
		"JobSearchQueryScreenJobsQuery": "search",
		"FetchDraftTweets":              "compose",
		"CreateScheduledTweet":          "compose",
		"CreateGrokConversation":        "compose",
		"DMNew":                         "compose",
		"ListLatestTweetsTimeline":      "groups",
		"CommunityTweetsTimeline":       "groups",
		"MuteList":                      "groups",
		"UnmoderateTweet":               "groups",
		"moderatorsSliceTimeline_Query": "groups",
		"UserTweets":                    "users",
		"UserRepliesTimeline":           "users",
		"Retweeters":                    "users",
		"BlueVerifiedFollowers":         "users",
		"Viewer":                        "users",
		"accountOverviewDailyQuery":     "users",
		"HomeTimeline":                  "timeline",
		"Bookmarks":                     "timeline",
		"Likes":                         "timeline",
		"ExploreSidebar":                "timeline",
		"TweetDetail":                   "tweets",
		"CreateBookmark":                "tweets",
		"FavoriteTweet":                 "tweets",
		"ConversationControlChange":     "tweets",
		"ConversationControlDelete":     "tweets",
		"AudioSpaceById":                "other",
		"scheduledCallsApiSearchPeople": "calls",
		"scheduledCallsApiList":         "calls",
		"externalCalendarLinksList":     "calls",
	}
	for op, want := range cases {
		if got := opFamily(op).key; got != want {
			t.Errorf("opFamily(%q) = %q, want %q", op, got, want)
		}
	}
}

// TestEveryOpHasAFamily checks only the operations classified "other" by hand
// fall through every family, so a new op in ops.json gets a real line colour
// or a deliberate entry here.
func TestEveryOpHasAFamily(t *testing.T) {
	raw, err := os.ReadFile("../../xapi/ops.json")
	if err != nil {
		t.Fatalf("read ops.json: %v", err)
	}
	var ops map[string]json.RawMessage
	if err := json.Unmarshal(raw, &ops); err != nil {
		t.Fatalf("parse ops.json: %v", err)
	}
	other := []string{"ArticleEntitiesSlice", "AudioSpaceById", "BirdwatchCreateNote", "BirdwatchCreateRating", "BirdwatchDeleteNote", "BirdwatchDeleteRating", "BirdwatchFetchBirdwatchProfile", "BirdwatchFetchContributorNotesSlice", "BirdwatchFetchNotes", "BirdwatchFetchOneNote", "BirdwatchFetchPublicData", "BroadcastQuery", "JobScreenQuery", "LocationSelectorQuery", "TopicByRestId"}
	for op := range ops {
		if opFamily(op).key == "other" && !slices.Contains(other, op) {
			t.Errorf("%s falls into the other family; give it a family or list it as other", op)
		}
	}
}

func lockAt(op string, until time.Time) store.AccountLock {
	return store.AccountLock{Op: op, UnlockUntil: until}
}

// stateOf returns the state of station id on the line for op.
func stateOf(t *testing.T, m RailMap, op string, id int64) Station {
	t.Helper()
	for _, l := range m.Lines {
		if l.Op != op {
			continue
		}
		for _, s := range l.Stations {
			if s.ID == id {
				return s
			}
		}
	}
	t.Fatalf("no station %d on line %q", id, op)
	return Station{}
}

// TestBuildRailMapFollowsRotationOrder checks each station's state follows the
// order Pool.Next applies: a disabled account is never picked, a capped one is
// benched for every op, and a lock matters only on its own op. A lock on a
// disabled or capped account does not hide that broader state.
func TestBuildRailMapFollowsRotationOrder(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	accs := []store.Account{
		{ID: 5, Label: "e_user", Enabled: true},
		{ID: 1, Label: "a_user", Enabled: true},
		{ID: 2, Label: "b_user", Enabled: true},
		{ID: 3, Label: "c_user", Enabled: false},
		{ID: 4, Label: "d_user", Enabled: true, DailyDate: "2026-03-10", DailyCount: 100},
	}
	locks := map[int64][]store.AccountLock{
		2: {lockAt("SearchTimeline", now.Add(5*time.Minute))},
		3: {lockAt("SearchTimeline", now.Add(5*time.Minute))},
		4: {lockAt("SearchTimeline", now.Add(5*time.Minute))},
		5: {lockAt("UserTweets", now.Add(-time.Minute))}, // ended
	}

	m := buildRailMap(accs, locks, 100, now)

	if len(m.Lines) != 2 || !m.Lines[0].Trunk || m.Lines[1].Op != "SearchTimeline" {
		t.Fatalf("lines = %+v, want the trunk then SearchTimeline only", m.Lines)
	}
	assertStates(t, m, "All operations", map[int64]string{1: stateReady, 2: stateReady, 3: stateDisabled, 4: stateCapped, 5: stateReady})
	assertStates(t, m, "SearchTimeline", map[int64]string{1: stateReady, 2: stateLocked, 3: stateDisabled, 4: stateCapped, 5: stateReady})
	// Capped and disabled accounts are named once, on the trunk; an operation
	// line names only the accounts locked on it.
	assertLabeled(t, m, "All operations", []int64{3, 4})
	assertLabeled(t, m, "SearchTimeline", []int64{2})
	if ids := stationIDs(m.Lines[0]); !slices.Equal(ids, []int64{1, 2, 3, 4, 5}) {
		t.Errorf("trunk station order = %v, want ids ascending", ids)
	}
	if m.Enabled != 4 || m.Capped != 1 || m.Disabled != 1 || m.LockedOps != 1 {
		t.Errorf("counts enabled=%d capped=%d disabled=%d lockedOps=%d, want 4 1 1 1", m.Enabled, m.Capped, m.Disabled, m.LockedOps)
	}
}

// assertStates checks the state of each listed station on the line for op.
func assertStates(t *testing.T, m RailMap, op string, want map[int64]string) {
	t.Helper()
	for id, w := range want {
		if got := stateOf(t, m, op, id).State; got != w {
			t.Errorf("%s station %d = %s, want %s", op, id, got, w)
		}
	}
}

// assertLabeled checks exactly the listed stations on the line for op carry
// a label.
func assertLabeled(t *testing.T, m RailMap, op string, want []int64) {
	t.Helper()
	var got []int64
	for _, l := range m.Lines {
		if l.Op != op {
			continue
		}
		for _, s := range l.Stations {
			if s.Labeled {
				got = append(got, s.ID)
			}
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s labels stations %v, want %v", op, got, want)
	}
}

func stationIDs(l Line) []int64 {
	ids := make([]int64, 0, len(l.Stations))
	for _, s := range l.Stations {
		ids = append(ids, s.ID)
	}
	return ids
}

// TestLockBarScale checks a lone lock's bar is its time left on a scale of
// the longest lock rounded up to 15 minutes (the 429 lock of Pool.Fail): 5
// minutes is a third of 15, 40 minutes is 40/45 of a bar, and a lock under a
// second still shows.
func TestLockBarScale(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		left     time.Duration
		pct      int
		leftText string
	}{
		{5 * time.Minute, 33, "5m"},
		{15 * time.Minute, 100, "15m"},
		{40 * time.Minute, 89, "40m"},
		{90 * time.Minute, 100, "1h 30m"},
		{20 * time.Second, 2, "<1m"},
		{time.Second, 1, "<1m"},
	}
	for _, c := range cases {
		accs := []store.Account{{ID: 1, Label: "a_user", Enabled: true}}
		locks := map[int64][]store.AccountLock{1: {lockAt("SearchTimeline", now.Add(c.left))}}
		s := stateOf(t, buildRailMap(accs, locks, 0, now), "SearchTimeline", 1)
		if s.Pct != c.pct || s.Left != c.leftText {
			t.Errorf("%v left: pct=%d left=%q, want %d %q", c.left, s.Pct, s.Left, c.pct, c.leftText)
		}
	}
}

// TestLongerLockDrawsLongerBar checks bar length stays equal to time left past
// 15 minutes: a 16- and a 17-minute lock on one map share a 30-minute scale,
// so the 17-minute bar is the longer one (16/30 and 17/30).
func TestLongerLockDrawsLongerBar(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	accs := []store.Account{{ID: 1, Label: "a_user", Enabled: true}, {ID: 2, Label: "b_user", Enabled: true}}
	locks := map[int64][]store.AccountLock{
		1: {lockAt("SearchTimeline", now.Add(16*time.Minute))},
		2: {lockAt("UserTweets", now.Add(17*time.Minute))},
	}

	m := buildRailMap(accs, locks, 0, now)

	a, b := stateOf(t, m, "SearchTimeline", 1), stateOf(t, m, "UserTweets", 2)
	if a.Pct != 53 || b.Pct != 57 {
		t.Errorf("bars = %d, %d, want 53, 57", a.Pct, b.Pct)
	}
}

// TestLinesSortByFamily checks lines follow the family order, so related ops
// sit next to each other.
func TestLinesSortByFamily(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	until := now.Add(time.Minute)
	accs := []store.Account{{ID: 1, Label: "a_user", Enabled: true}}
	locks := map[int64][]store.AccountLock{1: {
		lockAt("CreateTweet", until), lockAt("UserTweets", until),
		lockAt("HomeTimeline", until), lockAt("SearchTimeline", until), lockAt("Followers", until),
	}}

	m := buildRailMap(accs, locks, 0, now)

	var got []string
	for _, l := range m.Lines[1:] {
		got = append(got, l.Op)
	}
	want := []string{"SearchTimeline", "Followers", "UserTweets", "HomeTimeline", "CreateTweet"}
	if !slices.Equal(got, want) {
		t.Errorf("line order = %v, want %v", got, want)
	}
}

// TestAccountLocksListOnlyRunningLocks checks the Accounts row shows the locks
// still in force, in the map's line order, each with its own time left. A lock
// whose time has passed no longer holds the account back, so it is not shown.
func TestAccountLocksListOnlyRunningLocks(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	ls := []store.AccountLock{
		lockAt("CreateTweet", now.Add(2*time.Minute)),
		lockAt("UserTweets", now),
		lockAt("SearchTimeline", now.Add(10*time.Minute)),
	}

	got := lockViews(ls, now, 20*time.Minute)

	if len(got) != 2 || got[0].Op != "SearchTimeline" || got[1].Op != "CreateTweet" {
		t.Fatalf("locks = %+v, want SearchTimeline then CreateTweet", got)
	}
	if got[0].Left != "10m" || got[1].Left != "2m" {
		t.Errorf("time left = %q, %q, want 10m, 2m", got[0].Left, got[1].Left)
	}
	if got[0].Pct != 50 || got[1].Pct != 10 {
		t.Errorf("bars on a 20m scale = %d, %d, want 50, 10", got[0].Pct, got[1].Pct)
	}
}

// TestLocksOnBenchedAccountsDrawNoLine checks a lock held only by a disabled
// or capped account draws no line and is not counted. Pool.Next skips those
// accounts for every operation before it looks at locks, so such a lock holds
// nothing back and the operation is not locked.
func TestLocksOnBenchedAccountsDrawNoLine(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	accs := []store.Account{
		{ID: 1, Label: "a_user", Enabled: true},
		{ID: 2, Label: "b_user", Enabled: false},
		{ID: 3, Label: "c_user", Enabled: true, DailyDate: "2026-03-10", DailyCount: 100},
	}
	locks := map[int64][]store.AccountLock{
		2: {lockAt("UserTweets", now.Add(5*time.Minute))},
		3: {lockAt("SearchTimeline", now.Add(5*time.Minute))},
	}

	m := buildRailMap(accs, locks, 100, now)

	if len(m.Lines) != 1 || m.LockedOps != 0 {
		t.Errorf("lines = %d, lockedOps = %d, want only the trunk and 0", len(m.Lines), m.LockedOps)
	}
}

// TestEmptyPoolHasNoLines checks a pool with no accounts draws no line, so
// the page shows its add-account call instead of an empty track.
func TestEmptyPoolHasNoLines(t *testing.T) {
	m := buildRailMap(nil, nil, 0, time.Now())
	if len(m.Lines) != 0 || m.Accounts != 0 {
		t.Errorf("empty pool = %+v, want no lines", m)
	}
}
