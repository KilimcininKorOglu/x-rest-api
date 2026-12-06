package xapi

import (
	"errors"
	"strings"
	"testing"
)

// TestFetchBundlesFailsOnAnyBundle checks that one unreadable bundle fails the
// whole fetch with an error naming that URL, and that no partial set is returned.
func TestFetchBundlesFailsOnAnyBundle(t *testing.T) {
	const bad = "https://example.com/api.b.js"
	urls := []string{"https://example.com/main.a.js", bad, "https://example.com/main.c.js"}
	fetch := func(u string) (string, error) {
		if u == bad {
			return "", errors.New("connection reset")
		}
		return "js:" + u, nil
	}
	got, err := fetchBundles(urls, fetch)
	if err == nil {
		t.Fatalf("fetchBundles returned %d bundles and no error, want an error", len(got))
	}
	if !strings.Contains(err.Error(), bad) || !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("error %q does not name the failed URL and cause", err)
	}
	if got != nil {
		t.Errorf("partial result returned: %v", got)
	}
}

// TestFetchBundlesReturnsAllInOrder checks the success path keeps every bundle.
func TestFetchBundlesReturnsAllInOrder(t *testing.T) {
	urls := []string{"https://example.com/main.a.js", "https://example.com/api.b.js"}
	got, err := fetchBundles(urls, func(u string) (string, error) { return "js:" + u, nil })
	if err != nil {
		t.Fatalf("fetchBundles: %v", err)
	}
	if len(got) != 2 || got[0] != "js:"+urls[0] || got[1] != "js:"+urls[1] {
		t.Errorf("bundles = %v", got)
	}
}

// TestScanFeatureSwitches checks that per-op featureSwitches names are pulled from
// a bundle-shaped string, one entry per op, first occurrence wins.
func TestScanFeatureSwitches(t *testing.T) {
	js := `a={queryId:"q1",operationName:"SearchTimeline",operationType:"query",` +
		`metadata:{featureSwitches:["flag_a","flag_b"],fieldToggles:["x"]}},` +
		`b={queryId:"q2",operationName:"UserTweets",metadata:{featureSwitches:["flag_c"]}}`
	m := scanFeatureSwitches([]string{js})
	if got := m["SearchTimeline"]; len(got) != 2 || got[0] != "flag_a" || got[1] != "flag_b" {
		t.Errorf("SearchTimeline flags = %v", got)
	}
	if got := m["UserTweets"]; len(got) != 1 || got[0] != "flag_c" {
		t.Errorf("UserTweets flags = %v", got)
	}
}

// TestScanQueryIDs checks operationName -> queryId extraction.
func TestScanQueryIDs(t *testing.T) {
	js := `x={queryId:"ABC123",operationName:"SearchTimeline"},y={queryId:"DEF456",operationName:"UserTweets"}`
	m := scanQueryIDs([]string{js})
	if m["SearchTimeline"] != "ABC123" || m["UserTweets"] != "DEF456" {
		t.Errorf("ids = %v", m)
	}
}
