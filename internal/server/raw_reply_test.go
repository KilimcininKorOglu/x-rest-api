package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Replies x.com sent with HTTP 200 (measured), reduced to their shape.
const (
	// BookmarkFoldersSlice for an account without bookmark folders access.
	foldersDeniedBody = `{"data":{"viewer":{"user_results":{"result":{"__typename":"User"}}}},` +
		`"errors":[{"message":"Authorization: User is not authorized to use bookmark collections.",` +
		`"code":37,"extensions":{"code":37,"kind":"Permissions","name":"AuthorizationError"},` +
		`"path":["viewer","user_results","result","bookmark_collections_slice"]}]}`
	// GenericTimelineById for a timeline id x.com does not know.
	timelineFailedBody = `{"data":{},"errors":[{"message":"Internal server error",` +
		`"locations":[{"line":2,"column":3}],"path":["timeline"]}]}`
	// A partial result: data with records next to an error (the list banner error).
	partialBody = `{"data":{"list":{"name":"Example"}},"errors":[{"message":"banner","code":214}]}`
)

// TestRawReplyWithoutDataIsAnError checks a raw route answers an x.com reply
// that carries errors and no data with an error status, never HTTP 200: a
// Permissions error is 403, any other error 502. A reply with data, errors or
// not, stays x.com's reply under 200. The account is neither disabled nor
// locked, because neither error says anything about the account's health.
func TestRawReplyWithoutDataIsAnError(t *testing.T) {
	cases := []struct {
		name, body, url string
		status          int
		text            string
	}{
		{"permission", foldersDeniedBody, "/v1/bookmarks/folders", http.StatusForbidden, "not authorized to use bookmark collections"},
		{"no data", timelineFailedBody, "/v1/trends?category=VGltZWxpbmU6Example", http.StatusBadGateway, "Internal server error"},
		{"partial", partialBody, "/v1/trends", http.StatusOK, `"name":"Example"`},
		{"empty", `{"data":{}}`, "/v1/trends", http.StatusOK, `"data":{}`},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t, body: tc.body}
		s := rawServer(t, rec)
		req := httptest.NewRequest(http.MethodGet, tc.url, nil)
		req.Header.Set("X-Account", "alice")
		w := httptest.NewRecorder()
		if strings.HasPrefix(tc.url, "/v1/bookmarks") {
			s.bookmarkFolders(w, req)
		} else {
			s.trends(w, req)
		}
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.text) {
			t.Errorf("%s: status %d body %s; want %d with %q", tc.name, w.Code, w.Body.String(), tc.status, tc.text)
		}
		checkAccountUntouched(t, s, tc.name)
	}
}

// checkAccountUntouched asserts alice is still enabled and holds no lock.
func checkAccountUntouched(t *testing.T, s *Server, name string) {
	t.Helper()
	acct, err := s.store.GetAccountByLabel("alice")
	if err != nil {
		t.Fatalf("%s: read account: %v", name, err)
	}
	locks, err := s.store.ActiveLocksByAccount()
	if err != nil {
		t.Fatalf("%s: read locks: %v", name, err)
	}
	if !acct.Enabled || len(locks[acct.ID]) > 0 {
		t.Errorf("%s: account enabled=%v locks=%v; want enabled and no lock", name, acct.Enabled, locks[acct.ID])
	}
}
