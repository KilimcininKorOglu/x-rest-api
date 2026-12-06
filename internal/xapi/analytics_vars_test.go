package xapi

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestAnalyticsVarsSendsEmptyMetricList checks requested_metrics is never sent
// as null: x.com answers a null list with 422 "cannot be null" and accepts [].
func TestAnalyticsVarsSendsEmptyMetricList(t *testing.T) {
	b, err := json.Marshal(analyticsVars("", "", "Daily", nil, false))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if !strings.Contains(string(b), `"requested_metrics":[]`) {
		t.Errorf("variables = %s, want requested_metrics as []", b)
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
