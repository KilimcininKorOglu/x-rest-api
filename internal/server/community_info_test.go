package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// communityBody is a CommunityByRestId reply in the shape x.com sends for a
// known Community, with synthetic values.
const communityBody = `{"data":{"communityResults":{"result":{"__typename":"Community","id_str":"12",` +
	`"name":"Example Club","member_count":120,"moderator_count":3,"join_policy":"Open","role":"NonMember",` +
	`"creator_results":{"result":{"__typename":"User","rest_id":"11","core":{"screen_name":"alice"}}}}}}}`

// unknownCommunityBody is x.com's reply for an id it has no Community for
// (measured on 0, 1 and int64 max): 200, no errors, only the type name.
const unknownCommunityBody = `{"data":{"communityResults":{"result":{"__typename":"CommunityUnavailable"}}}}`

// serveCommunity sends url to the /v1/communities/{id} handler from v1Routes.
func serveCommunity(t *testing.T, rec *opRecorder, url string) *httptest.ResponseRecorder {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Path == "/v1/communities/{id}" {
			router.Get(rt.Path, rt.Handler)
		}
	}
	req := httptest.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// TestCommunityRoute checks the route reads CommunityByRestId with the
// communityId variable the x.com client sends and answers with typed fields.
func TestCommunityRoute(t *testing.T) {
	rec := &opRecorder{t: t, body: communityBody}
	w := serveCommunity(t, rec, "/v1/communities/12")
	if len(rec.ops) != 1 || rec.ops[0] != "CommunityByRestId" || rec.vars[0]["communityId"] != "12" {
		t.Fatalf("ops %v vars %v; want one CommunityByRestId call with communityId 12", rec.ops, rec.vars)
	}
	var got struct {
		Data xapi.Community `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status %d body %s (decode: %v)", w.Code, w.Body.String(), err)
	}
	if got.Data.Creator == nil {
		t.Fatalf("data = %+v; want a creator", got.Data)
	}
	d := got.Data
	summary := fmt.Sprintf("%s|%s|%d|%d|%s|%s|%s", d.ID, d.Name, d.MemberCount, d.ModeratorCount,
		d.JoinPolicy, d.Role, d.Creator.ScreenName)
	if want := "12|Example Club|120|3|Open|NonMember|alice"; summary != want {
		t.Errorf("data = %s; want %s", summary, want)
	}
}

// TestCommunityRouteUnknownID checks an id x.com has no Community for is a 404,
// while the raw reply stays x.com's 200, as for other unknown ids.
func TestCommunityRouteUnknownID(t *testing.T) {
	rec := &opRecorder{t: t, body: unknownCommunityBody}
	if w := serveCommunity(t, rec, "/v1/communities/1"); w.Code != http.StatusNotFound {
		t.Errorf("parsed: status %d body %s; want 404", w.Code, w.Body.String())
	}
	if w := serveCommunity(t, rec, "/v1/communities/1?raw=true"); w.Code != http.StatusOK {
		t.Errorf("raw: status %d body %s; want 200", w.Code, w.Body.String())
	}
}
