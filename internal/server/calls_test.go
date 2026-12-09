package server

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

// serveCalls sends one GET with alice pinned through a router that holds the
// X Calls read routes, with rec standing in for x.com.
func serveCalls(t *testing.T, rec *opRecorder, url string) (*Server, *httptest.ResponseRecorder) {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	router.Get("/v1/calls", s.getCalls)
	router.Get("/v1/calls/people", s.callPeople)
	router.Get("/v1/users/{handle}/calls", s.userCalls)
	req := httptest.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return s, w
}

// TestCallReadsRefuseBadQueries checks every malformed window or people query
// is a 400 before any request to x.com. x.com keeps calendar times in whole
// minutes and answers a window that ends at or before its start with an empty
// list (measured), and the people search takes 1 to 50.
func TestCallReadsRefuseBadQueries(t *testing.T) {
	urls := []string{
		"/v1/calls?from=abc",
		"/v1/calls?from=-60",
		"/v1/calls?from=1796940001",
		"/v1/calls?to=1796940030",
		"/v1/calls?from=1796940000&to=1796940000",
		"/v1/calls?from=1796943600&to=1796940000",
		"/v1/users/alice/calls?from=60.5",
		"/v1/calls/people",
		"/v1/calls/people?q=%20%20",
		"/v1/calls/people?q=al&count=0",
		"/v1/calls/people?q=al&count=51",
		"/v1/calls/people?q=al&count=eight",
	}
	for _, url := range urls {
		rec := &opRecorder{t: t}
		s, w := serveCalls(t, rec, url)
		if w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
			t.Errorf("%s: status %d after %d upstream calls; want 400 with none", url, w.Code, len(rec.ops))
		}
		checkAccountUntouched(t, s)
	}
}

// TestCallWindowDefaults checks a read without from and to covers the next 30
// days from the current minute.
func TestCallWindowDefaults(t *testing.T) {
	now := time.Unix(1796940059, 0)
	from, to, err := callWindow(httptest.NewRequest(http.MethodGet, "/v1/calls", nil), now)
	if err != nil {
		t.Fatal(err)
	}
	if from != 1796940000 || to != 1796940000+30*24*3600 {
		t.Errorf("window %d..%d; want 1796940000 and 30 days later", from, to)
	}
	from, to, err = callWindow(httptest.NewRequest(http.MethodGet, "/v1/calls?from=1796943600", nil), now)
	if err != nil {
		t.Fatal(err)
	}
	if from != 1796943600 || to != 1796943600+30*24*3600 {
		t.Errorf("window %d..%d; want 1796943600 and 30 days later", from, to)
	}
}

// TestCallReadsSendTheirOps checks the parsed reads ask x.com for the op and
// variables of the X Calls app: the window as strings of minutes, the user's
// rest id, and the app's 8 people when count is absent.
func TestCallReadsSendTheirOps(t *testing.T) {
	cases := []struct {
		url, op string
		want    map[string]any
	}{
		{"/v1/calls?from=1796940000&to=1796943600", "scheduledCallsApiList",
			map[string]any{"fromMin": "29949000", "toMin": "29949060"}},
		{"/v1/users/12/calls?from=1796940000&to=1796943600", "scheduledCallsApiListUser",
			map[string]any{"restId": "12", "fromMin": "29949000", "toMin": "29949060"}},
		{"/v1/calls/people?q=%20al%20", "scheduledCallsApiSearchPeople",
			map[string]any{"query": "al", "count": float64(8)}},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t}
		_, w := serveCalls(t, rec, tc.url)
		last := len(rec.ops) - 1
		if w.Code != http.StatusOK || last < 0 || rec.ops[last] != tc.op {
			t.Errorf("%s: status %d ops %v; want 200 after %s", tc.url, w.Code, rec.ops, tc.op)
			continue
		}
		for k, v := range tc.want {
			if rec.vars[last][k] != v {
				t.Errorf("%s: %s = %#v; want %#v", tc.url, k, rec.vars[last][k], v)
			}
		}
	}
}
