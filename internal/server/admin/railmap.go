package admin

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"x-rest-api/internal/store"
)

// The rotation map draws the account pool as a transit diagram: every
// operation with an active lock is a line, every account is a station on it.
// A trunk line comes first and shows each account's state for all operations.

// Station states, in the order rotation checks them (Pool.Next): a disabled
// account is never picked, a capped one is benched for every operation, a
// locked one only for the operation that locked it.
const (
	stateReady    = "ready"
	stateLocked   = "locked"
	stateDisabled = "disabled"
	stateCapped   = "capped"
)

// lockStep is the shortest full bar and the step the bar scale grows by: the
// longest fixed lock Pool.Fail sets (a 429).
const lockStep = 15 * time.Minute

// barScale is the lock length drawn as a full bar at now: the longest running
// lock, rounded up to a whole lockStep. Locks from x-rate-limit-reset can run
// past 15 minutes; one scale for the whole page keeps every bar's length equal
// to its time left, so a 17-minute lock draws longer than a 16-minute one.
func barScale(locks map[int64][]store.AccountLock, now time.Time) time.Duration {
	longest := time.Duration(0)
	for _, ls := range locks {
		for _, l := range ls {
			longest = max(longest, l.UnlockUntil.Sub(now))
		}
	}
	steps := max(1, (longest+lockStep-1)/lockStep)
	return steps * lockStep
}

// family is a group of operations drawn in one line colour.
type family struct {
	key, name string
	prefix    []string // lowercase name prefixes
	contains  []string // lowercase name fragments
}

// families are tried in order and the first match wins, so an operation whose
// name holds several words (ListLatestTweetsTimeline) lands in the family its
// subject belongs to rather than in the one its suffix names.
var families = []family{
	{key: "calls", name: "Calls", prefix: []string{"scheduledcalls", "externalcalendar"}},
	{key: "search", name: "Search", contains: []string{"search"}},
	{key: "compose", name: "Compose", prefix: []string{"dm"}, contains: []string{"grok", "draft", "scheduled"}},
	{key: "groups", name: "Lists & communities", contains: []string{"list", "communit", "moderat", "membersslice"}},
	{key: "users", name: "Users", contains: []string{"user", "follower", "following", "viewer", "favoriters", "retweeters", "account", "publickeys"}},
	{key: "timeline", name: "Timelines", contains: []string{"timeline", "home", "explore", "trend", "storytopic", "notification", "likes", "bookmarks", "bookmarkfolder"}},
	{key: "tweets", name: "Tweets", contains: []string{"tweet", "favorite", "bookmark", "conversationcontrol"}},
}

var otherFamily = family{key: "other", name: "Other"}

// opFamily returns the family an operation's line is drawn in.
func opFamily(op string) family {
	lower := strings.ToLower(op)
	for _, f := range families {
		if f.matches(lower) {
			return f
		}
	}
	return otherFamily
}

func (f family) matches(lower string) bool {
	for _, p := range f.prefix {
		if strings.HasPrefix(lower, p) {
			return true
		}
	}
	for _, c := range f.contains {
		if strings.Contains(lower, c) {
			return true
		}
	}
	return false
}

// familyRank orders lines by family, so related operations sit together.
func familyRank(key string) int {
	if i := slices.IndexFunc(families, func(f family) bool { return f.key == key }); i >= 0 {
		return i
	}
	return len(families)
}

// Station is one account on one line.
type Station struct {
	ID    int64
	Label string
	State string
	Until time.Time // unlock time, set for stateLocked
	Left  string    // time left until Until, e.g. "12m"
	Pct   int       // lock bar length on the lockScale, 1-100
	// Labeled marks the stations the map names: on the trunk every account
	// that is not ready, on an operation line only the accounts locked on it.
	// A capped or disabled account is named once, on the trunk, so with many
	// accounts the operation lines are not buried under repeated labels.
	Labeled bool
}

// Line is one operation, or the trunk that stands for all of them.
type Line struct {
	Op         string
	Family     string
	FamilyName string
	Trunk      bool
	Stations   []Station
}

// RailMap is the whole diagram plus the counts the summary strip shows.
type RailMap struct {
	Lines     []Line
	Accounts  int
	Enabled   int
	Capped    int
	Disabled  int
	LockedOps int
	AsOf      time.Time
}

// buildRailMap lays out the pool at now. accounts are drawn in id order;
// locks that ended before now are ignored.
func buildRailMap(accounts []store.Account, locks map[int64][]store.AccountLock, dailyLimit int, now time.Time) RailMap {
	accs := slices.SortedFunc(slices.Values(accounts), func(a, b store.Account) int { return cmp.Compare(a.ID, b.ID) })
	m := RailMap{Accounts: len(accs), AsOf: now}
	if len(accs) == 0 {
		return m
	}
	base := make(map[int64]string, len(accs))
	for _, a := range accs {
		base[a.ID] = baseState(a, dailyLimit, now)
		m.count(base[a.ID])
	}
	m.Lines = append(m.Lines, trunkLine(accs, base))
	scale := barScale(locks, now)
	for _, op := range lockedOps(locks, base, now) {
		m.Lines = append(m.Lines, opLine(op, accs, base, locks, now, scale))
	}
	m.LockedOps = len(m.Lines) - 1
	return m
}

func (m *RailMap) count(state string) {
	switch state {
	case stateDisabled:
		m.Disabled++
	case stateCapped:
		m.Enabled++
		m.Capped++
	default:
		m.Enabled++
	}
}

// baseState is an account's state for every operation, before per-op locks.
func baseState(a store.Account, limit int, now time.Time) string {
	switch {
	case !a.Enabled:
		return stateDisabled
	case store.OverDailyCap(a, limit, now):
		return stateCapped
	default:
		return stateReady
	}
}

func trunkLine(accs []store.Account, base map[int64]string) Line {
	l := Line{Op: "All operations", Family: "trunk", FamilyName: "All operations", Trunk: true}
	for _, a := range accs {
		l.Stations = append(l.Stations, Station{ID: a.ID, Label: a.Label, State: base[a.ID], Labeled: base[a.ID] != stateReady})
	}
	return l
}

func opLine(op string, accs []store.Account, base map[int64]string, locks map[int64][]store.AccountLock, now time.Time, scale time.Duration) Line {
	f := opFamily(op)
	l := Line{Op: op, Family: f.key, FamilyName: f.name}
	for _, a := range accs {
		s := Station{ID: a.ID, Label: a.Label, State: base[a.ID]}
		if until, ok := lockUntil(locks[a.ID], op, now); ok && s.State == stateReady {
			s.State, s.Until, s.Labeled = stateLocked, until, true
			s.Left, s.Pct = timeLeft(until.Sub(now)), lockPct(until.Sub(now), scale)
		}
		l.Stations = append(l.Stations, s)
	}
	return l
}

// lockedOps returns every operation a lock still holds back at now, by family
// and then by name. Only a ready account's lock counts: rotation skips a
// disabled or capped account for every operation, so its locks change nothing.
func lockedOps(locks map[int64][]store.AccountLock, base map[int64]string, now time.Time) []string {
	seen := map[string]bool{}
	for id, ls := range locks {
		if base[id] != stateReady {
			continue
		}
		for _, l := range ls {
			if l.UnlockUntil.After(now) {
				seen[l.Op] = true
			}
		}
	}
	ops := make([]string, 0, len(seen))
	for op := range seen {
		ops = append(ops, op)
	}
	slices.SortFunc(ops, func(a, b string) int {
		return cmp.Or(cmp.Compare(familyRank(opFamily(a).key), familyRank(opFamily(b).key)), cmp.Compare(a, b))
	})
	return ops
}

// LockView is one running lock as the Accounts table shows it.
type LockView struct {
	Op     string
	Family string
	Until  time.Time
	Left   string
	Pct    int
}

// lockViews returns an account's locks still running at now, ordered like the
// map's lines, with bars drawn on scale (barScale over every account's locks).
func lockViews(ls []store.AccountLock, now time.Time, scale time.Duration) []LockView {
	var out []LockView
	for _, l := range ls {
		if !l.UnlockUntil.After(now) {
			continue
		}
		d := l.UnlockUntil.Sub(now)
		out = append(out, LockView{Op: l.Op, Family: opFamily(l.Op).key, Until: l.UnlockUntil, Left: timeLeft(d), Pct: lockPct(d, scale)})
	}
	slices.SortFunc(out, func(a, b LockView) int {
		return cmp.Or(cmp.Compare(familyRank(a.Family), familyRank(b.Family)), cmp.Compare(a.Op, b.Op))
	})
	return out
}

func lockUntil(ls []store.AccountLock, op string, now time.Time) (time.Time, bool) {
	for _, l := range ls {
		if l.Op == op && l.UnlockUntil.After(now) {
			return l.UnlockUntil, true
		}
	}
	return time.Time{}, false
}

// lockPct is the bar length for d left on scale, at least 1 so a lock about to
// end still shows.
func lockPct(d, scale time.Duration) int {
	return min(100, max(1, int(math.Round(float64(d)/float64(scale)*100))))
}

// timeLeft renders d rounded up to the minute: "<1m", "12m", "1h 5m".
func timeLeft(d time.Duration) string {
	if d < time.Minute {
		return "<1m"
	}
	mins := int(math.Ceil(d.Minutes()))
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	return fmt.Sprintf("%dh %dm", mins/60, mins%60)
}
