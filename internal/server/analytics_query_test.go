package server

import (
	"net/url"
	"slices"
	"testing"
)

// TestAnalyticsQueryDefaultsToDaily checks the default granularity is one x.com
// accepts: AccountOverviewQuery answers Day, Hour, Total and Monthly with 422
// and accepts Daily and Weekly.
func TestAnalyticsQueryDefaultsToDaily(t *testing.T) {
	if g, _ := analyticsQuery(url.Values{}); g != "Daily" {
		t.Errorf("default granularity = %q, want Daily", g)
	}
	if g, _ := analyticsQuery(url.Values{"granularity": {"Weekly"}}); g != "Weekly" {
		t.Errorf("explicit granularity = %q, want Weekly kept", g)
	}
}

// TestAnalyticsQueryDropsEmptyMetrics checks that blank names in the comma list
// are not sent to x.com as metric "".
func TestAnalyticsQueryDropsEmptyMetrics(t *testing.T) {
	cases := map[string][]string{
		"":                         nil,
		",":                        nil,
		"Engagements,,Impressions": {"Engagements", "Impressions"},
		" Engagements , ":          {"Engagements"},
	}
	for raw, want := range cases {
		if _, got := analyticsQuery(url.Values{"metrics": {raw}}); !slices.Equal(got, want) {
			t.Errorf("metrics=%q: got %q, want %q", raw, got, want)
		}
	}
}
