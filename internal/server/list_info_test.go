package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// listBody is a ListByRestId reply in the shape x.com sends for a real list.
const listBody = `{"data":{"list":{"id":"TGlzdDo0MA==","id_str":"40","name":"Example list",` +
	`"description":"Lists of examples","member_count":3,"subscriber_count":2,"mode":"Public",` +
	`"following":false,"is_member":false,"facepile_urls":[]}}}`

// unknownListBody is x.com's reply for a list id it has no list for: 200, no
// errors, a list that only echoes the id and has no name.
const unknownListBody = `{"data":{"list":{"facepile_urls":[],"id":"TGlzdDox","id_str":"1"}}}`

// serveListInfo sends url to the /v1/lists/{listId} GET handlers taken from
// v1Routes: the list itself and its tweets, members and subscribers.
func serveListInfo(t *testing.T, rec *opRecorder, url string) *httptest.ResponseRecorder {
	t.Helper()
	return serveIDReads(t, rec, "/v1/lists/{listId}", url)
}

// serveIDReads sends url to every GET handler of v1Routes whose path starts
// with prefix.
func serveIDReads(t *testing.T, rec *opRecorder, prefix, url string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if strings.HasPrefix(rt.Path, prefix) && rt.Method == http.MethodGet {
			router.Get(rt.Path, rt.Handler)
		}
	}
	req := apiReq(http.MethodGet, url, hdr...)
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// TestListInfoRoute checks a real list is answered with its name and counts.
func TestListInfoRoute(t *testing.T) {
	rec := &opRecorder{t: t, body: listBody}
	w := serveListInfo(t, rec, "/v1/lists/40")
	if len(rec.ops) != 1 || rec.ops[0] != "ListByRestId" || rec.vars[0]["listId"] != "40" {
		t.Fatalf("ops %v vars %v; want one ListByRestId call with listId 40", rec.ops, rec.vars)
	}
	var got struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status %d body %s (decode: %v)", w.Code, w.Body.String(), err)
	}
	if got.Data["id"] != "40" || got.Data["name"] != "Example list" || got.Data["member_count"] != float64(3) {
		t.Errorf("answer %s; want list 40 named Example list with 3 members", w.Body.String())
	}
}

// TestListInfoUnknownID checks an id x.com has no list for is a 404 instead of
// a list with no name, while the raw reply stays x.com's 200.
func TestListInfoUnknownID(t *testing.T) {
	rec := &opRecorder{t: t, body: unknownListBody}
	if w := serveListInfo(t, rec, "/v1/lists/1"); w.Code != http.StatusNotFound {
		t.Errorf("parsed: status %d body %s; want 404", w.Code, w.Body.String())
	}
	if w := serveIDReads(t, rec, "/v1/lists/{listId}", "/v1/lists/1", "Accept", mediaRaw); w.Code != http.StatusOK {
		t.Errorf("raw: status %d body %s; want 200", w.Code, w.Body.String())
	}
}

// TestListInfoRefusesBadID checks an id x.com cannot read (not a digit run, or
// past int64) is a 400 on every list read and both branches, and never reaches
// x.com. x.com answers such an id with no data, so the list itself gave 502 and
// its tweets, members and subscribers gave an empty 200.
func TestListInfoRefusesBadID(t *testing.T) {
	bad := []string{"abc", "12a", "-5", "%2B12", "%00", "9223372036854775808", "99999999999999999999"}
	for _, sub := range []string{"", "/tweets", "/members", "/subscribers"} {
		for _, id := range bad {
			for _, accept := range []string{mediaJSON, mediaRaw} {
				rec := &opRecorder{t: t, body: listBody}
				url := "/v1/lists/" + id + sub
				if w := serveIDReads(t, rec, "/v1/lists/{listId}", url, "Accept", accept); w.Code != http.StatusBadRequest || len(rec.ops) != 0 {
					t.Errorf("%s (%s): status %d ops %v; want 400 and no x.com call", url, accept, w.Code, rec.ops)
				}
			}
		}
	}
}

// TestListReadsAcceptNumericID checks the id guard lets a numeric id through to
// x.com on every list read.
func TestListReadsAcceptNumericID(t *testing.T) {
	for _, sub := range []string{"", "/tweets", "/members", "/subscribers"} {
		rec := &opRecorder{t: t, body: listBody}
		serveListInfo(t, rec, "/v1/lists/40"+sub)
		if len(rec.ops) != 1 {
			t.Errorf("/v1/lists/40%s: ops %v; want one x.com call", sub, rec.ops)
		}
	}
}
