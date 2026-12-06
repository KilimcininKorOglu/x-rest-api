package xapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// wantAllMetrics is the full AccountOverviewQuery metric set of the x.com web
// client, which it requests when the caller names no metric.
const wantAllMetrics = `"requested_metrics":["Engagements","Impressions","ProfileVisits","Follows","Replies","Likes","Retweets","Bookmark","Share","UrlClicks","CreateTweet","CreateQuote","CreateReply","Unfollows"]`

// TestAnalyticsVarsDefaultsToAllMetrics checks that no metrics (nil or empty)
// asks for every metric and is never sent as null, which x.com answers with 422.
func TestAnalyticsVarsDefaultsToAllMetrics(t *testing.T) {
	for _, metrics := range [][]string{nil, {}} {
		b, err := json.Marshal(analyticsVars("", "", "Daily", metrics, false))
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if !strings.Contains(string(b), wantAllMetrics) {
			t.Errorf("metrics %#v: variables = %s, want all 14 metrics", metrics, b)
		}
	}
}

// TestAllAnalyticsMetricsIsNotShared checks a caller changing the returned
// default cannot change the next call's default.
func TestAllAnalyticsMetricsIsNotShared(t *testing.T) {
	allAnalyticsMetrics()[0] = "Changed"
	if got := allAnalyticsMetrics()[0]; got != "Engagements" {
		t.Errorf("first default metric = %q after a caller changed its copy, want Engagements", got)
	}
}

// TestAnalyticsVarsKeepsMetrics checks given metric names are sent as is.
func TestAnalyticsVarsKeepsMetrics(t *testing.T) {
	b, err := json.Marshal(analyticsVars("", "", "Daily", []string{"Engagements", "Impressions"}, true))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"requested_metrics":["Engagements","Impressions"]`) {
		t.Errorf("variables = %s, want the two metrics", b)
	}
}
