package server

import (
	"net/http"
	"testing"
)

// meMoves is the /v1/me table of the route standard: each read or write of
// the account's own data, at its old place and at its place under /v1/me.
var meMoves = []routeMove{
	{"GET", "/v1/account/me", "GET", "/v1/me"},
	{"PATCH", "/v1/account/profile", "PATCH", "/v1/me/profile"},
	{"PUT", "/v1/account/profile/image", "PUT", "/v1/me/profile/image"},
	{"PUT", "/v1/account/profile/banner", "PUT", "/v1/me/profile/banner"},
	{"POST", "/v1/account/username", "PUT", "/v1/me/username"},
	{"POST", "/v1/account/password", "PUT", "/v1/me/password"},
	{"GET", "/v1/home", "GET", "/v1/me/home"},
	{"GET", "/v1/home/following", "GET", "/v1/me/home/following"},
	{"GET", "/v1/bookmarks", "GET", "/v1/me/bookmarks"},
	{"GET", "/v1/bookmarks/folders", "GET", "/v1/me/bookmarks/folders"},
	{"POST", "/v1/bookmarks/folders", "POST", "/v1/me/bookmarks/folders"},
	{"GET", "/v1/bookmarks/folders/{folderId}", "GET", "/v1/me/bookmarks/folders/{folderId}"},
	{"PATCH", "/v1/bookmarks/folders/{folderId}", "PATCH", "/v1/me/bookmarks/folders/{folderId}"},
	{"DELETE", "/v1/bookmarks/folders/{folderId}", "DELETE", "/v1/me/bookmarks/folders/{folderId}"},
	{"POST", "/v1/bookmarks/folders/{folderId}/tweets/{tweetId}", "POST", "/v1/me/bookmarks/folders/{folderId}/tweets/{tweetId}"},
	{"DELETE", "/v1/bookmarks/folders/{folderId}/tweets/{tweetId}", "DELETE", "/v1/me/bookmarks/folders/{folderId}/tweets/{tweetId}"},
	{"GET", "/v1/mutes", "GET", "/v1/me/mutes"},
	{"GET", "/v1/blocks", "GET", "/v1/me/blocks"},
	{"GET", "/v1/notifications", "GET", "/v1/me/notifications"},
	{"GET", "/v1/spaces/live", "GET", "/v1/me/spaces/live"},
	{"GET", "/v1/suggestions", "GET", "/v1/me/suggestions"},
	{"GET", "/v1/suggestions/creators", "GET", "/v1/me/suggestions/creators"},
	{"GET", "/v1/drafts", "GET", "/v1/me/drafts"},
	{"POST", "/v1/drafts", "POST", "/v1/me/drafts"},
	{"PATCH", "/v1/drafts/{draftId}", "PATCH", "/v1/me/drafts/{draftId}"},
	{"DELETE", "/v1/drafts/{draftId}", "DELETE", "/v1/me/drafts/{draftId}"},
	{"GET", "/v1/scheduled", "GET", "/v1/me/scheduled-tweets"},
	{"POST", "/v1/scheduled", "POST", "/v1/me/scheduled-tweets"},
	{"PATCH", "/v1/scheduled/{scheduledTweetId}", "PATCH", "/v1/me/scheduled-tweets/{scheduledTweetId}"},
	{"DELETE", "/v1/scheduled/{scheduledTweetId}", "DELETE", "/v1/me/scheduled-tweets/{scheduledTweetId}"},
	{"GET", "/v1/lists", "GET", "/v1/me/lists"},
	{"GET", "/v1/follow-requests/incoming", "GET", "/v1/me/follow-requests/incoming"},
	{"GET", "/v1/follow-requests/outgoing", "GET", "/v1/me/follow-requests/outgoing"},
	{"POST", "/v1/users/{handle}/follow-request/accept", "PUT", "/v1/me/follow-requests/incoming/{handle}"},
	{"POST", "/v1/users/{handle}/follow-request/deny", "DELETE", "/v1/me/follow-requests/incoming/{handle}"},
	{"DELETE", "/v1/users/{handle}/follow-request", "DELETE", "/v1/me/follow-requests/outgoing/{handle}"},
	{"GET", "/v1/users/{handle}/articles", "GET", "/v1/me/articles"},
}

// nameMoves is the rename table of the route standard: a verb or a query
// string gives way to a noun path.
var nameMoves = []routeMove{
	{"GET", "/v1/tweets/{tweetId}/result", "GET", "/v1/tweets/{tweetId}/single"},
	{"POST", "/v1/notes", "POST", "/v1/tweets/long"},
	{"GET", "/v1/users/{handle}/lists/memberships", "GET", "/v1/users/{handle}/list-memberships"},
	{"GET", "/v1/lists/by-slug", "GET", "/v1/users/{handle}/lists/{slug}"},
}

// toggleMoves is the toggle table of the route standard: one noun path per
// toggle, where POST turns it on and DELETE turns it off.
var toggleMoves = []routeMove{
	{"POST", "/v1/tweets/{tweetId}/unlike", "DELETE", "/v1/tweets/{tweetId}/like"},
	{"POST", "/v1/lists/{listId}/subscribe", "POST", "/v1/lists/{listId}/subscription"},
	{"DELETE", "/v1/lists/{listId}/subscribe", "DELETE", "/v1/lists/{listId}/subscription"},
	{"POST", "/v1/communities/{communityId}/join", "POST", "/v1/communities/{communityId}/membership"},
	{"DELETE", "/v1/communities/{communityId}/join", "DELETE", "/v1/communities/{communityId}/membership"},
	{"GET", "/v1/communities/{communityId}/hashtag/{tag}", "GET", "/v1/communities/{communityId}/hashtags/{tag}"},
}

// routeMove is one row of a route rename: the old method and path, and the
// method and path that replace them.
type routeMove struct{ oldMethod, oldPath, newMethod, newPath string }

// servedRows returns every "METHOD path" of the /v1 route table.
func servedRows() map[string]bool {
	rows := map[string]bool{}
	for _, rt := range (&Server{}).v1Routes() {
		rows[rt.Method+" "+rt.Path] = true
	}
	return rows
}

// checkMoves fails for each old row still in rows and each new row missing.
func checkMoves(t *testing.T, rows map[string]bool, moves []routeMove) {
	t.Helper()
	for _, m := range moves {
		if old := m.oldMethod + " " + m.oldPath; rows[old] {
			t.Errorf("%s is still served; it moved to %s %s", old, m.newMethod, m.newPath)
		}
		if moved := m.newMethod + " " + m.newPath; !rows[moved] {
			t.Errorf("%s is not served", moved)
		}
	}
}

// TestAccountRoutesLiveUnderMe checks every route of the account's own data
// moved under /v1/me: the old row is gone from the route table and the new
// row is in it. POST /v1/lists stays, because a new list is no account data.
func TestAccountRoutesLiveUnderMe(t *testing.T) {
	rows := servedRows()
	checkMoves(t, rows, meMoves)
	if !rows[http.MethodPost+" /v1/lists"] {
		t.Error("POST /v1/lists is not served")
	}
	if !rows[http.MethodGet+" /v1/me/articles/drafts"] {
		t.Error("GET /v1/me/articles/drafts is not served")
	}
}

// TestRenamedRoutesUseNounPaths checks each rename of the route standard: the
// old row is gone and the new noun path is served.
func TestRenamedRoutesUseNounPaths(t *testing.T) {
	checkMoves(t, servedRows(), nameMoves)
}

// TestTogglesUseOneNounPath checks each toggle answers on one noun path:
// the verb paths are gone, and the like is undone with DELETE on /like.
func TestTogglesUseOneNounPath(t *testing.T) {
	rows := servedRows()
	checkMoves(t, rows, toggleMoves)
	if !rows[http.MethodPost+" /v1/tweets/{tweetId}/like"] {
		t.Error("POST /v1/tweets/{tweetId}/like is not served")
	}
}
