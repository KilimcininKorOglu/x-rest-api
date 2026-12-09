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

// serveCommunity sends url to the /v1/communities/{communityId} handler from v1Routes
// and returns the reply and the server, so a test can read the account state.
// It sends no X-Account: the read rotates, and only a rotating read locks an
// account on an upstream 404.
func serveCommunity(t *testing.T, rec *opRecorder, url string, hdr ...string) (*httptest.ResponseRecorder, *Server) {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Path == "/v1/communities/{communityId}" {
			router.Get(rt.Path, rt.Handler)
		}
	}
	req := apiReq(http.MethodGet, url, hdr...)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w, s
}

// TestCommunityRoute checks the route reads CommunityByRestId with the
// communityId variable the x.com client sends and answers with typed fields.
func TestCommunityRoute(t *testing.T) {
	rec := &opRecorder{t: t, body: communityBody}
	w, _ := serveCommunity(t, rec, "/v1/communities/12")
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

// TestCommunityRouteUnknownID checks an id x.com has no Community for is a 404
// with the account left enabled and unlocked, while the raw reply stays x.com's
// 200, as for other unknown ids.
func TestCommunityRouteUnknownID(t *testing.T) {
	rec := &opRecorder{t: t, body: unknownCommunityBody}
	w, s := serveCommunity(t, rec, "/v1/communities/1")
	if w.Code != http.StatusNotFound {
		t.Errorf("parsed: status %d body %s; want 404", w.Code, w.Body.String())
	}
	assertAccountUntouched(t, s)
	assertNoLocks(t, s, "/v1/communities/1")
	if w, _ := serveCommunity(t, rec, "/v1/communities/1", "Accept", mediaRaw); w.Code != http.StatusOK {
		t.Errorf("raw: status %d body %s; want 200", w.Code, w.Body.String())
	}
}
