package xapi

import (
	"errors"
	"testing"
)

// queryNotFoundBody is x.com's reply body to a GraphQL request whose queryId it
// does not know (measured live: HTTP 404 on UserByScreenName with a made-up
// queryId).
const queryNotFoundBody = `{"message":"Query not found"}`

// TestQueryNotFound checks only x.com's unknown-queryId reply counts, so a 404
// from a stale transaction key (empty body) or any other 404 does not.
func TestQueryNotFound(t *testing.T) {
	cases := []struct {
		name string
		up   UpstreamError
		want bool
	}{
		{"unknown queryId", UpstreamError{Status: 404, Body: queryNotFoundBody}, true},
		{"stale key, empty body", UpstreamError{Status: 404}, false},
		{"other 404 message", UpstreamError{Status: 404, Body: `{"message":"Not found"}`}, false},
		{"message in another status", UpstreamError{Status: 400, Body: queryNotFoundBody}, false},
		{"not JSON", UpstreamError{Status: 404, Body: "Query not found"}, false},
		{"message in errors array", UpstreamError{Status: 404, Body: `{"errors":[{"message":"Query not found"}]}`}, false},
	}
	for _, c := range cases {
		if got := c.up.QueryNotFound(); got != c.want {
			t.Errorf("%s: QueryNotFound = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestKeyRetrySkipsAnUnknownQuery checks a read refused for an unknown queryId is
// sent once and asks for no new key, because a new key cannot fix the queryId.
func TestKeyRetrySkipsAnUnknownQuery(t *testing.T) {
	sends, rebuilds := 0, 0
	send := func() (int, int, error) {
		sends++
		return 0, 1, &UpstreamError{Op: "UserByScreenName", Status: 404, Body: queryNotFoundBody}
	}
	rebuild := func(int) bool { rebuilds++; return true }
	_, err := sendWithKeyRetry(send, rebuild, true)
	var up *UpstreamError
	if !errors.As(err, &up) || !up.QueryNotFound() {
		t.Fatalf("err = %v; want the unknown-queryId reply", err)
	}
	if sends != 1 || rebuilds != 0 {
		t.Errorf("sends %d, rebuilds %d; want 1 send and no rebuild", sends, rebuilds)
	}
}
