package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

// serveListInfo sends url to the /v1/lists/{id} handler taken from v1Routes.
func serveListInfo(t *testing.T, rec *opRecorder, url string) *httptest.ResponseRecorder {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Path == "/v1/lists/{id}" && rt.Method == http.MethodGet {
			router.Get(rt.Path, rt.Handler)
		}
	}
	req := httptest.NewRequest(http.MethodGet, url, nil)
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
	if w := serveListInfo(t, rec, "/v1/lists/1?raw=true"); w.Code != http.StatusOK {
		t.Errorf("raw: status %d body %s; want 200", w.Code, w.Body.String())
	}
}
