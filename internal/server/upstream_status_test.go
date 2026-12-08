package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"x-rest-api/internal/xapi"
)

// upstreamStatusCases pairs the status x.com sent with the status the caller must
// get: an error status is mirrored so rate limits stay visible, and a failure x.com
// reported inside a 2xx or 3xx reply is a bad gateway, never a success.
var upstreamStatusCases = []struct {
	upstream, want int
}{
	{http.StatusOK, http.StatusBadGateway},
	{http.StatusFound, http.StatusBadGateway},
	{http.StatusTooManyRequests, http.StatusTooManyRequests},
	{http.StatusNotFound, http.StatusNotFound},
}

func upstreamErr(status int) *xapi.UpstreamError {
	return &xapi.UpstreamError{Op: "UserByScreenName", Status: status, Code: -1, Msg: "DeadlineExceeded: Unspecified"}
}

func TestFailNeverAnswersAnUpstreamErrorAsSuccess(t *testing.T) {
	for _, c := range upstreamStatusCases {
		rec := httptest.NewRecorder()
		fail(rec, httptest.NewRequest(http.MethodGet, "/v1/users/example_user", nil), upstreamErr(c.upstream))
		if rec.Code != c.want {
			t.Errorf("upstream %d: fail wrote %d, want %d", c.upstream, rec.Code, c.want)
		}
	}
}

// TestFailAnswersARefusedSearchAsRateLimited checks a search x.com refused for
// the account inside a 200 reply reaches the caller as 429, like a rate limit.
func TestFailAnswersARefusedSearchAsRateLimited(t *testing.T) {
	refused := &xapi.UpstreamError{Op: "SearchTimeline", Status: http.StatusOK, Msg: "Internal server error", Refused: true}
	rec := httptest.NewRecorder()
	fail(rec, httptest.NewRequest(http.MethodGet, "/v1/search?q=example", nil), refused)
	if rec.Code != http.StatusTooManyRequests {
		t.Errorf("fail wrote %d, want 429", rec.Code)
	}
}

func TestV2FailNeverAnswersAnUpstreamErrorAsSuccess(t *testing.T) {
	for _, c := range upstreamStatusCases {
		rec := httptest.NewRecorder()
		writeV2Fail(rec, httptest.NewRequest(http.MethodGet, "/2/users/by/username/example_user", nil), upstreamErr(c.upstream))
		if rec.Code != c.want {
			t.Errorf("upstream %d: writeV2Fail wrote %d, want %d", c.upstream, rec.Code, c.want)
		}
	}
}
