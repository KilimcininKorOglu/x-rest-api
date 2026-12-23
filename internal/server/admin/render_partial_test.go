package admin

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPartialFailureSendsNoHalfTable checks a table refresh whose template
// fails midway is a 500 with no table markup: htmx swaps a 200 into the page,
// so half a table would replace the whole one.
func TestPartialFailureSendsNoHalfTable(t *testing.T) {
	captureLog(t)
	h := New(openStore(t), nil, nil, nil)
	rec := httptest.NewRecorder()
	h.renderPartial(rec, httptest.NewRequest(http.MethodGet, "/admin/logs/table", nil), "logs", "logstable",
		map[string]any{"Logs": "not a list of rows"})
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "<table") {
		t.Errorf("status %d body %q, want 500 and no table", rec.Code, rec.Body)
	}
}
