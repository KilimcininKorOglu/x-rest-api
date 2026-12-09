package server

import (
	"slices"
	"testing"
)

// TestAccountlessRoutes checks which /v1 rows are marked as reading with no
// account: the oEmbed and the syndication profile handlers call the session
// directly and never take an account from the pool, so X-Account pins nothing
// there. Every other row reads or writes through an account.
func TestAccountlessRoutes(t *testing.T) {
	want := []string{"/v1/feeds", "/v1/feeds", "/v1/feeds/{feedId}", "/v1/tweets/{tweetId}/oembed", "/v1/users/{handle}/tweets/syndication"}
	var got []string
	for _, rt := range (&Server{}).v1Routes() {
		if rt.Accountless {
			got = append(got, rt.Path)
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("accountless routes %v, want %v", got, want)
	}
}
