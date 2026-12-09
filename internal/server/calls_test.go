package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// callSearchPaths are the X Calls read rows.
var callSearchPaths = []string{"/v1/calls/search", "/v1/calls/people/search", "/v1/users/{handle}/calls/search"}

// serveCalls sends one POST with alice pinned to the X Calls read rows of
// v1Routes, with rec standing in for x.com.
func serveCalls(t *testing.T, rec *opRecorder, url, body string, hdr ...string) (*Server, *httptest.ResponseRecorder) {
	t.Helper()
	w, s := serveRead(t, rec, callSearchPaths, url, body, append(hdr, "X-Account", "alice")...)
	return s, w
}

// TestCallReadsRefuseBadBodies checks every malformed window or people search
// is a 400 before any request to x.com. x.com keeps calendar times in whole
// minutes and answers a window that ends at or before its start with an empty
// list (measured); a body that is not one JSON object of the documented fields
// is refused too.
func TestCallReadsRefuseBadBodies(t *testing.T) {
	cases := []struct{ url, body string }{
		{"/v1/calls/search", `{"from":"abc"}`},
		{"/v1/calls/search", `{"from":-60}`},
		{"/v1/calls/search", `{"from":1796940001}`},
		{"/v1/calls/search", `{"to":1796940030}`},
		{"/v1/calls/search", `{"from":1796940000,"to":1796940000}`},
		{"/v1/calls/search", `{"from":1796943600,"to":1796940000}`},
		{"/v1/calls/search", `{"from":1796940000,"until":1796943600}`},
		{"/v1/calls/search", `not json`},
		{"/v1/users/alice/calls/search", `{"from":60.5}`},
		{"/v1/calls/people/search", ``},
		{"/v1/calls/people/search", `{"q":"  "}`},
		{"/v1/calls/people/search", `{"q":"al"} {"q":"bo"}`},
		{"/v1/calls/people/search", `{"q":"` + strings.Repeat("a", 64<<10) + `"}`},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t}
		s, w := serveCalls(t, rec, tc.url, tc.body)
		if w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
			t.Errorf("%s %.40s: status %d after %d upstream calls; want 400 with none", tc.url, tc.body, w.Code, len(rec.ops))
		}
		checkAccountUntouched(t, s)
	}
}

// TestCallPeopleRefusesBadCount checks an X-Count outside 1 to 50 on the
// people search is a 400 naming 50, before any request to x.com.
func TestCallPeopleRefusesBadCount(t *testing.T) {
	for _, count := range []string{"0", "51", "eight", "-1", "1000000000"} {
		rec := &opRecorder{t: t}
		s, w := serveCalls(t, rec, "/v1/calls/people/search", `{"q":"al"}`, "X-Count", count)
		if w.Code != http.StatusBadRequest || len(rec.ops) != 0 || !strings.Contains(w.Body.String(), "50") {
			t.Errorf("X-Count %q: status %d body %s after %d upstream calls; want 400 naming 50 with none", count, w.Code, w.Body.String(), len(rec.ops))
		}
		checkAccountUntouched(t, s)
	}
}

// TestCallWindowDefaults checks a read without from and to covers the next 30
// days from the current minute, and one with only from the 30 days after it.
func TestCallWindowDefaults(t *testing.T) {
	now := time.Unix(1796940059, 0)
	from, to, err := callWindowBody{}.window(now)
	if err != nil {
		t.Fatal(err)
	}
	if from != 1796940000 || to != 1796940000+30*24*3600 {
		t.Errorf("window %d..%d; want 1796940000 and 30 days later", from, to)
	}
	start := int64(1796943600)
	from, to, err = callWindowBody{From: &start}.window(now)
	if err != nil {
		t.Fatal(err)
	}
	if from != 1796943600 || to != 1796943600+30*24*3600 {
		t.Errorf("window %d..%d; want 1796943600 and 30 days later", from, to)
	}
}

// TestCallReadsSendTheirOps checks the parsed reads ask x.com for the op and
// variables of the X Calls app: the window as strings of minutes, the user's
// rest id, and the app's 8 people when X-Count is absent. An empty body is a
// calendar read with the default window.
func TestCallReadsSendTheirOps(t *testing.T) {
	cases := []struct {
		url, body, op string
		want          map[string]any
	}{
		{"/v1/calls/search", `{"from":1796940000,"to":1796943600}`, "scheduledCallsApiList",
			map[string]any{"fromMin": "29949000", "toMin": "29949060"}},
		{"/v1/calls/search", ``, "scheduledCallsApiList", nil},
		{"/v1/users/12/calls/search", `{"from":1796940000,"to":1796943600}`, "scheduledCallsApiListUser",
			map[string]any{"restId": "12", "fromMin": "29949000", "toMin": "29949060"}},
		{"/v1/calls/people/search", `{"q":" al "}`, "scheduledCallsApiSearchPeople",
			map[string]any{"query": "al", "count": float64(8)}},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t}
		_, w := serveCalls(t, rec, tc.url, tc.body)
		last := len(rec.ops) - 1
		if w.Code != http.StatusOK || last < 0 || rec.ops[last] != tc.op {
			t.Errorf("%s %s: status %d ops %v; want 200 after %s", tc.url, tc.body, w.Code, rec.ops, tc.op)
			continue
		}
		for k, v := range tc.want {
			if rec.vars[last][k] != v {
				t.Errorf("%s: %s = %#v; want %#v", tc.url, k, rec.vars[last][k], v)
			}
		}
	}
}
