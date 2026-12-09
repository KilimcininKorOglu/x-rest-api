package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// listTimelines maps each list timeline route to the data.list field its x.com
// reply carries.
var listTimelines = []struct{ sub, field string }{
	{"/tweets", "tweets_timeline"},
	{"/members", "members_timeline"},
	{"/subscribers", "subscribers_timeline"},
}

// serveListTimeline sends url to the list GET handlers of a server whose x.com
// answers rec's body, and returns the answer and the server.
func serveListTimeline(t *testing.T, rec *opRecorder, url string, hdr ...string) (*httptest.ResponseRecorder, *Server) {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if strings.HasPrefix(rt.Path, "/v1/lists/{listId}") && rt.Method == http.MethodGet {
			router.Get(rt.Path, rt.Handler)
		}
	}
	req := apiReq(http.MethodGet, url, hdr...)
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w, s
}

// TestListTimelinesUnknownID checks a list x.com shows the account no list for
// is a 404 on the tweets, members and subscribers routes (the tweets RSS form
// included), with the account left enabled and unlocked, while the raw reply
// stays x.com's 200. x.com answers such an id with an empty object under
// data.list.<field> (measured for ids 1 and an unseen list); before, the routes
// answered an empty 200.
func TestListTimelinesUnknownID(t *testing.T) {
	for _, lt := range listTimelines {
		body := fmt.Sprintf(`{"data":{"list":{%q:{}}}}`, lt.field)
		url := "/v1/lists/1" + lt.sub
		w, s := serveListTimeline(t, &opRecorder{t: t, body: body}, url)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: status %d body %s; want 404", url, w.Code, w.Body.String())
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, url)
		if w, _ := serveListTimeline(t, &opRecorder{t: t, body: body}, url, "Accept", mediaRaw); w.Code != http.StatusOK {
			t.Errorf("%s raw: status %d; want 200", url, w.Code)
		}
	}
	body := `{"data":{"list":{"tweets_timeline":{}}}}`
	if w, _ := serveListTimeline(t, &opRecorder{t: t, body: body}, "/v1/lists/1/tweets", "Accept", mediaRSS); w.Code != http.StatusNotFound {
		t.Errorf("rss: status %d body %s; want 404", w.Code, w.Body.String())
	}
}

// TestListTimelinesBadCursor checks a real list read with a cursor x.com cannot
// use is an upstream failure (502) on the parsed and raw replies, not a 404 that
// names an existing list as missing, with the account left enabled and
// unlocked. x.com answers it with the empty field of an unknown list plus a
// DependencyError (measured with cursor "abc" on all three ops).
func TestListTimelinesBadCursor(t *testing.T) {
	for _, lt := range listTimelines {
		body := fmt.Sprintf(`{"data":{"list":{%q:{}}},"errors":[{"message":"Dependency: Unspecified",`+
			`"name":"DependencyError","path":["list",%q,"timeline"]}]}`, lt.field, lt.field)
		for _, accept := range []string{mediaJSON, mediaRaw} {
			checkFailedListRead(t, body, "/v1/lists/40"+lt.sub, "abc", "Accept", accept, "X-Cursor", "abc")
		}
	}
}

// checkFailedListRead sends url with hdr to a server whose x.com answers body
// and checks the answer is 502 with the account left enabled and unlocked, and,
// when cursor is set, that x.com got that cursor.
func checkFailedListRead(t *testing.T, body, url, cursor string, hdr ...string) {
	t.Helper()
	rec := &opRecorder{t: t, body: body}
	w, s := serveListTimeline(t, rec, url, hdr...)
	if w.Code != http.StatusBadGateway {
		t.Errorf("%s %v: status %d body %s; want 502", url, hdr, w.Code, w.Body.String())
	}
	if cursor != "" && (len(rec.vars) == 0 || rec.vars[0]["cursor"] != cursor) {
		t.Errorf("%s %v: vars %v; want the cursor %s sent to x.com", url, hdr, rec.vars, cursor)
	}
	assertAccountUntouched(t, s)
	assertNoLocks(t, s, url)
}

// TestListTimelinesErrorIsNotUnknownList checks a reply that empties the
// timeline field and carries an error x.com gives no retry class is not
// answered as a missing list: only an error-free empty field means the list
// does not exist for the account. Such a reply is an upstream error, as every
// other 200 reply with errors and no data is, so the route answers 502 and
// leaves the account enabled and unlocked.
func TestListTimelinesErrorIsNotUnknownList(t *testing.T) {
	for _, lt := range listTimelines {
		body := fmt.Sprintf(`{"data":{"list":{%q:{}}},"errors":[{"message":"Internal server error",`+
			`"path":["list",%q,"timeline"]}]}`, lt.field, lt.field)
		checkFailedListRead(t, body, "/v1/lists/40"+lt.sub, "")
	}
}

// TestListTimelinesEmptyList checks a list the account can see that holds no
// tweets, members or subscribers stays an empty 200: x.com sends it a timeline
// with no records (measured on an empty list of the account's own).
func TestListTimelinesEmptyList(t *testing.T) {
	for _, lt := range listTimelines {
		body := fmt.Sprintf(`{"data":{"list":{%q:{"timeline":{"instructions":[]}}}}}`, lt.field)
		url := "/v1/lists/40" + lt.sub
		w, _ := serveListTimeline(t, &opRecorder{t: t, body: body}, url)
		if w.Code != http.StatusOK {
			t.Errorf("%s: status %d body %s; want 200", url, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), `"data":[]`) {
			t.Errorf("%s: body %s; want an empty data list", url, w.Body.String())
		}
	}
}
