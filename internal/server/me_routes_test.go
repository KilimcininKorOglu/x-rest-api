package server

import (
	"net/http"
	"testing"
)

// meMoves is the /v1/me table of the route standard: each read or write of
// the account's own data, at its old place and at its place under /v1/me.
var meMoves = []struct{ oldMethod, oldPath, newMethod, newPath string }{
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
}

// TestAccountRoutesLiveUnderMe checks every route of the account's own data
// moved under /v1/me: the old row is gone from the route table and the new
// row is in it. POST /v1/lists stays, because a new list is no account data.
func TestAccountRoutesLiveUnderMe(t *testing.T) {
	rows := map[string]bool{}
	for _, rt := range (&Server{}).v1Routes() {
		rows[rt.Method+" "+rt.Path] = true
	}
	for _, m := range meMoves {
		if old := m.oldMethod + " " + m.oldPath; rows[old] {
			t.Errorf("%s is still served; it moved to %s %s", old, m.newMethod, m.newPath)
		}
		if moved := m.newMethod + " " + m.newPath; !rows[moved] {
			t.Errorf("%s is not served", moved)
		}
	}
	if !rows[http.MethodPost+" /v1/lists"] {
		t.Error("POST /v1/lists is not served")
	}
}
