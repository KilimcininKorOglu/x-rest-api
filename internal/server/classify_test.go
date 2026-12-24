package server

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"x-rest-api/internal/xapi"
)

func TestClassifyUpstream(t *testing.T) {
	rlHas := &xapi.RateLimit{Remaining: 5}
	rlZero := &xapi.RateLimit{Remaining: 0, Reset: 1}
	cases := []struct {
		name string
		up   *xapi.UpstreamError
		rl   *xapi.RateLimit
		want upstreamKind
	}{
		{"auth code 32", &xapi.UpstreamError{Status: 401, Code: 32}, nil, kindBan},
		{"access denied 326", &xapi.UpstreamError{Status: 403, Code: 326}, nil, kindBan},
		{"suspended 64", &xapi.UpstreamError{Status: 403, Code: 64}, nil, kindBan},
		{"code 88 with budget", &xapi.UpstreamError{Status: 429, Code: 88}, rlHas, kindRateLimit},
		{"403 OK", &xapi.UpstreamError{Status: 403, Msg: "OK"}, nil, kindBan},
		{"features stale 336", &xapi.UpstreamError{Status: 400, Code: 336}, nil, kindFeaturesStale},
		{"loadshed -1", &xapi.UpstreamError{Status: 503, Code: -1}, nil, kindTransient},
		{"refused search 200", &xapi.UpstreamError{Op: "SearchTimeline", Status: 200, Msg: "Internal server error", Refused: true}, rlHas, kindRateLimit},
		{"timed-out 200 reply", &xapi.UpstreamError{Status: 200, Code: -1, Msg: "DeadlineExceeded: Unspecified"}, rlHas, kindTransient},
		{"http 429", &xapi.UpstreamError{Status: 429}, nil, kindRateLimit},
		{"remaining 0", &xapi.UpstreamError{Status: 200}, rlZero, kindRateLimit},
		{"http 404", &xapi.UpstreamError{Status: 404}, nil, kindRateLimit},
		{"unknown queryId 404", &xapi.UpstreamError{Status: 404, Body: `{"message":"Query not found"}`}, nil, kindFeaturesStale},
		{"other 404 message", &xapi.UpstreamError{Status: 404, Body: `{"message":"Not found"}`}, nil, kindRateLimit},
		{"html block", &xapi.UpstreamError{Status: 403, HTML: true}, nil, kindHTMLBlock},
		{"unknown", &xapi.UpstreamError{Status: 500}, nil, kindOther},
	}
	for _, c := range cases {
		if got := classifyUpstream(c.up, c.rl); got != c.want {
			t.Errorf("%s: classifyUpstream = %d, want %d", c.name, got, c.want)
		}
	}
}

// refreshCounter is a Server whose refresh counts its calls and returns err.
func refreshCounter(err error) (*Server, *atomic.Int32) {
	var calls atomic.Int32
	s := &Server{}
	s.SetRefresh(func() (int, error) { calls.Add(1); return 1, err })
	return s, &calls
}

// triggerAndWait runs triggerRefresh and waits until no refresh is in flight.
func triggerAndWait(t *testing.T, s *Server) {
	t.Helper()
	s.triggerRefresh()
	deadline := time.Now().Add(2 * time.Second)
	for !s.refreshing.TryLock() {
		if time.Now().After(deadline) {
			t.Fatal("refresh still running after 2s")
		}
		time.Sleep(time.Millisecond)
	}
	s.refreshing.Unlock()
}

// TestAutomaticRefreshWaitsAfterSuccess checks a second automatic refresh within
// 15 minutes of a successful one is skipped, and runs again once 15 minutes
// passed (the gap chosen for the queryId refresh).
func TestAutomaticRefreshWaitsAfterSuccess(t *testing.T) {
	s, calls := refreshCounter(nil)
	triggerAndWait(t, s)
	triggerAndWait(t, s)
	if got := calls.Load(); got != 1 {
		t.Fatalf("refreshes = %d after two triggers within the gap, want 1", got)
	}
	s.refreshedAt.Store(time.Now().Add(-16 * time.Minute).UnixNano())
	triggerAndWait(t, s)
	if got := calls.Load(); got != 2 {
		t.Errorf("refreshes = %d after the gap passed, want 2", got)
	}
}

// TestFailedRefreshStartsNoGap checks a failed automatic refresh leaves the next
// trigger free to try again.
func TestFailedRefreshStartsNoGap(t *testing.T) {
	s, calls := refreshCounter(errors.New("home page unavailable"))
	triggerAndWait(t, s)
	triggerAndWait(t, s)
	if got := calls.Load(); got != 2 {
		t.Errorf("refreshes = %d after a failed one, want 2", got)
	}
}

// TestUnknownQueryRefreshesWithoutRotating checks an unpinned read x.com refused
// for an unknown queryId starts a queryId refresh and fails the request instead
// of cooling the account and rotating. The server has no pool, so a lock would
// panic.
func TestUnknownQueryRefreshesWithoutRotating(t *testing.T) {
	refreshed := make(chan struct{}, 1)
	s := &Server{}
	s.SetRefresh(func() (int, error) { refreshed <- struct{}{}; return 1, nil })
	up := &xapi.UpstreamError{Op: "UserByScreenName", Status: 404, Body: `{"message":"Query not found"}`}
	if got := s.applyUpstreamEffect(t.Context(), up, 1, "UserByScreenName", false, nil); got != outcomeFail {
		t.Fatalf("applyUpstreamEffect = %d, want outcomeFail", got)
	}
	select {
	case <-refreshed:
	case <-time.After(2 * time.Second):
		t.Fatal("no queryId refresh started")
	}
}
