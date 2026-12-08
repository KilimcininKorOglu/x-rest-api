package xapi

import (
	"regexp"
	"slices"
	"testing"
)

// idLike matches a run of six or more digits: a user, tweet, list or community
// id, or a query that names one.
var idLike = regexp.MustCompile(`[0-9]{6,}`)

// idStrings returns every string under v that looks like it holds an id.
func idStrings(v any) []string {
	switch t := v.(type) {
	case string:
		if idLike.MatchString(t) {
			return []string{t}
		}
	case []any:
		var out []string
		for _, e := range t {
			out = append(out, idStrings(e)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, e := range t {
			out = append(out, idStrings(e)...)
		}
		return out
	}
	return nil
}

// TestOpsDefaultsHoldNoCapturedIDs checks no default variable in ops.json holds
// an id from a captured request. The repo is public, and a default the caller
// does not override (seenTweetIds) is sent to x.com with every request.
func TestOpsDefaultsHoldNoCapturedIDs(t *testing.T) {
	names := make([]string, 0, len(ops))
	for name := range ops {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if got := idStrings(ops[name].Variables); len(got) > 0 {
			t.Errorf("%s: default variables hold %d id-like value(s)", name, len(got))
		}
	}
}

// TestIDStrings checks the walk finds ids in nested strings, lists and maps and
// passes ids that are too short to name an account or a tweet.
func TestIDStrings(t *testing.T) {
	v := map[string]any{
		"userId":       "12",
		"rawQuery":     "from:example 1000001",
		"seenTweetIds": []any{"3000000001"},
		"nested":       map[string]any{"focalTweetId": "4000000001"},
		"count":        float64(20),
	}
	if got := len(idStrings(v)); got != 3 {
		t.Errorf("idStrings found %d values, want 3", got)
	}
}
