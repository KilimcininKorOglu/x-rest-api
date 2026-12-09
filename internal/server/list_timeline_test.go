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
	{"/rss", "tweets_timeline"},
	{"/members", "members_timeline"},
	{"/subscribers", "subscribers_timeline"},
}

// serveListTimeline sends url to the list GET handlers of a server whose x.com
// answers rec's body, and returns the answer and the server.
func serveListTimeline(t *testing.T, rec *opRecorder, url string) (*httptest.ResponseRecorder, *Server) {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if strings.HasPrefix(rt.Path, "/v1/lists/{id}") && rt.Method == http.MethodGet {
			router.Get(rt.Path, rt.Handler)
		}
	}
	req := httptest.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w, s
}

// TestListTimelinesUnknownID checks a list x.com shows the account no list for
// is a 404 on the tweets, rss, members and subscribers routes, with the account
// left enabled and unlocked, while the raw reply stays x.com's 200. x.com
// answers such an id with an empty object under data.list.<field> (measured
// for ids 1 and an unseen list); before, the routes answered an empty 200.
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
		if lt.sub == "/rss" {
			continue
		}
		if w, _ := serveListTimeline(t, &opRecorder{t: t, body: body}, url+"?raw=true"); w.Code != http.StatusOK {
			t.Errorf("%s raw: status %d; want 200", url, w.Code)
		}
	}
}

// TestListTimelinesBadCursor checks a real list read with a cursor x.com cannot
// use is an upstream failure (502) on the parsed and raw replies, not a 404 that
// names an existing list as missing, with the account left enabled and
// unlocked. x.com answers it with the empty field of an unknown list plus a
// DependencyError (measured with cursor "abc" on all three ops). The RSS feed
// sends no cursor and always reads the first page, so its case gets the same
// failed reply without one.
func TestListTimelinesBadCursor(t *testing.T) {
	for _, lt := range listTimelines {
		body := fmt.Sprintf(`{"data":{"list":{%q:{}}},"errors":[{"message":"Dependency: Unspecified",`+
			`"name":"DependencyError","path":["list",%q,"timeline"]}]}`, lt.field, lt.field)
		suffixes := []string{"?cursor=abc", "?cursor=abc&raw=true"}
		if lt.sub == "/rss" {
			suffixes = []string{""}
		}
		for _, suffix := range suffixes {
			checkFailedListRead(t, body, "/v1/lists/40"+lt.sub+suffix, suffix != "")
		}
	}
}

// checkFailedListRead sends url to a server whose x.com answers body and checks
// the answer is 502 with the account left enabled and unlocked, and, when
// sendsCursor, that x.com got the cursor "abc".
func checkFailedListRead(t *testing.T, body, url string, sendsCursor bool) {
	t.Helper()
	rec := &opRecorder{t: t, body: body}
	w, s := serveListTimeline(t, rec, url)
	if w.Code != http.StatusBadGateway {
		t.Errorf("%s: status %d body %s; want 502", url, w.Code, w.Body.String())
	}
	if sendsCursor && (len(rec.vars) == 0 || rec.vars[0]["cursor"] != "abc") {
		t.Errorf("%s: vars %v; want the cursor abc sent to x.com", url, rec.vars)
	}
	assertAccountUntouched(t, s)
	assertNoLocks(t, s, url)
}

// TestListTimelinesErrorIsNotUnknownList checks a reply that empties the
// timeline field and carries an error x.com gives no retry class is not
// answered as a missing list: only an error-free empty field means the list
// does not exist for the account. Such a reply stays a payload, as every other
// 200 reply with an unclassified error does, so the route answers 200.
func TestListTimelinesErrorIsNotUnknownList(t *testing.T) {
	for _, lt := range listTimelines {
		body := fmt.Sprintf(`{"data":{"list":{%q:{}}},"errors":[{"message":"Internal server error",`+
			`"path":["list",%q,"timeline"]}]}`, lt.field, lt.field)
		url := "/v1/lists/40" + lt.sub
		w, s := serveListTimeline(t, &opRecorder{t: t, body: body}, url)
		if w.Code != http.StatusOK {
			t.Errorf("%s: status %d body %s; want 200, not a not-found answer", url, w.Code, w.Body.String())
		}
		assertAccountUntouched(t, s)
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
		if lt.sub != "/rss" && !strings.Contains(w.Body.String(), `"data":[]`) {
			t.Errorf("%s: body %s; want an empty data list", url, w.Body.String())
		}
	}
}
