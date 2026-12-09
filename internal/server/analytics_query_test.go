package server

import (
	"slices"
	"strings"
	"testing"
	"time"
)

// TestAnalyticsBodyDefaultsToDaily checks the default granularity is one x.com
// accepts: AccountOverviewQuery answers Day, Hour, Total and Monthly with 422
// and accepts Daily and Weekly.
func TestAnalyticsBodyDefaultsToDaily(t *testing.T) {
	if g, _ := (analyticsBody{}).params(); g != "Daily" {
		t.Errorf("default granularity = %q, want Daily", g)
	}
	if g, _ := (analyticsBody{Granularity: "Weekly"}).params(); g != "Weekly" {
		t.Errorf("explicit granularity = %q, want Weekly kept", g)
	}
}

// TestAnalyticsBodyDropsEmptyMetrics checks that blank names in the metric
// list are not sent to x.com as metric "".
func TestAnalyticsBodyDropsEmptyMetrics(t *testing.T) {
	cases := []struct {
		in, want []string
	}{
		{nil, nil},
		{[]string{"", " "}, nil},
		{[]string{"Engagements", "", "Impressions"}, []string{"Engagements", "Impressions"}},
		{[]string{" Engagements ", " "}, []string{"Engagements"}},
	}
	for _, tc := range cases {
		if _, got := (analyticsBody{Metrics: tc.in}).params(); !slices.Equal(got, tc.want) {
			t.Errorf("metrics %q: got %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestOverviewWindow checks the overview window defaults to the 28 days up to
// now, reads unix milliseconds and RFC3339, and refuses any other value
// instead of reading the default window in its place.
func TestOverviewWindow(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	from, to, err := (overviewBody{}).window(now)
	if err != nil || !to.Equal(now) || !from.Equal(now.AddDate(0, 0, -28)) {
		t.Errorf("default window %v..%v err %v; want 28 days up to %v", from, to, err, now)
	}
	from, to, err = (overviewBody{From: "1796940000000", To: "2026-12-01T00:00:00Z"}).window(now)
	if err != nil || !from.Equal(time.UnixMilli(1796940000000)) || !to.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("window %v..%v err %v; want the two given times", from, to, err)
	}
	for _, b := range []overviewBody{{From: "yesterday"}, {To: "2026-12-01"}, {To: "1.5"}} {
		if _, _, err := b.window(now); err == nil || !strings.Contains(err.Error(), "RFC3339") {
			t.Errorf("%+v: err %v; want a refusal naming RFC3339", b, err)
		}
	}
}
