package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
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
	// A GraphQL reply for an account x.com locked (code 326).
	lockedBody = `{"data":{},"errors":[{"message":"To protect our users from spam and other malicious activity, this account is temporarily locked.","code":326}]}`
)

// TestRawReplyWithoutDataIsAnError checks a raw route answers an x.com reply
// that carries errors and no data with an error status, never HTTP 200: a
// Permissions error is 403, any other error 502. A reply with data, errors or
// not, stays x.com's reply under 200. The account is left enabled and unlocked,
// except for an error code the pool acts on everywhere: 326 (a locked account)
// disables it, as it does on any other route.
func TestRawReplyWithoutDataIsAnError(t *testing.T) {
	cases := []struct {
		name, body, url string
		status          int
		text            string
		disabled        bool
	}{
		{"permission", foldersDeniedBody, "/v1/me/bookmarks/folders", http.StatusForbidden, "not authorized to use bookmark collections", false},
		{"no data", timelineFailedBody, "/v1/trends/categories/VGltZWxpbmU6Example", http.StatusBadGateway, "Internal server error", false},
		{"partial", partialBody, "/v1/trends", http.StatusOK, `"name":"Example"`, false},
		{"empty", `{"data":{}}`, "/v1/trends", http.StatusOK, `"data":{}`, false},
		{"user by id", timelineFailedBody, "/v1/users/42", http.StatusBadGateway, "Internal server error", false},
		{"user by handle", timelineFailedBody, "/v1/users/example_user", http.StatusBadGateway, "Internal server error", false},
		{"locked account", lockedBody, "/v1/trends", http.StatusBadGateway, "temporarily locked", true},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t, body: tc.body}
		s := rawServer(t, rec)
		router := chi.NewRouter()
		for _, rt := range s.v1Routes() {
			switch rt.Path {
			case "/v1/me/bookmarks/folders", "/v1/trends", "/v1/trends/categories/{category}", "/v1/users/{handle}":
				if rt.Method == http.MethodGet {
					router.Get(rt.Path, rt.Handler)
				}
			}
		}
		req := apiReq(http.MethodGet, tc.url, "Accept", mediaRaw)
		req.Header.Set("X-Account", "alice")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.text) {
			t.Errorf("%s: status %d body %s; want %d with %q", tc.name, w.Code, w.Body.String(), tc.status, tc.text)
		}
		checkAccountState(t, s, tc.name, tc.disabled)
	}
}

// TestTypedReplyWithoutDataIsAnError checks a typed (parsed) read answers an
// x.com reply that carries errors and no data the way the raw read does: 403
// for a Permissions error, 404 for code 34, 502 for any other error, and a
// locked account (326) is disabled. Before, the parser read such a reply as an
// empty list and the route answered 200 (measured live on the folder read of an
// account without bookmark folders). A reply with no errors stays a 200.
func TestTypedReplyWithoutDataIsAnError(t *testing.T) {
	folderDenied := `{"data":{},"errors":[{"message":"Authorization: User is not authorized to use bookmark collections.","code":37,"extensions":{"code":37,"kind":"Permissions","name":"AuthorizationError"}}]}`
	missing := `{"data":{},"errors":[{"message":"Sorry, that page does not exist","code":34}]}`
	cases := []struct {
		name, body, url string
		status          int
		disabled        bool
	}{
		{"permission", folderDenied, "/v1/me/bookmarks/folders/40", http.StatusForbidden, false},
		{"not found", missing, "/v1/me/bookmarks", http.StatusNotFound, false},
		{"no data", timelineFailedBody, "/v1/me/bookmarks", http.StatusBadGateway, false},
		{"locked account", lockedBody, "/v1/me/bookmarks", http.StatusBadGateway, true},
		{"empty", `{"data":{}}`, "/v1/me/bookmarks", http.StatusOK, false},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t, body: tc.body}
		s := rawServer(t, rec)
		router := chi.NewRouter()
		router.Get("/v1/me/bookmarks", s.bookmarks)
		router.Get("/v1/me/bookmarks/folders/{folderId}", s.bookmarkFolderTweets)
		req := httptest.NewRequest(http.MethodGet, tc.url, nil)
		req.Header.Set("X-Account", "alice")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != tc.status {
			t.Errorf("%s: status %d body %s; want %d", tc.name, w.Code, w.Body.String(), tc.status)
		}
		checkAccountState(t, s, tc.name, tc.disabled)
	}
}

// checkAccountState asserts alice holds no lock and is disabled only when
// wantDisabled is set.
func checkAccountState(t *testing.T, s *Server, name string, wantDisabled bool) {
	t.Helper()
	acct, err := s.store.GetAccountByLabel("alice")
	if err != nil {
		t.Fatalf("%s: read account: %v", name, err)
	}
	locks, err := s.store.ActiveLocksByAccount()
	if err != nil {
		t.Fatalf("%s: read locks: %v", name, err)
	}
	if acct.Enabled == wantDisabled || len(locks[acct.ID]) > 0 {
		t.Errorf("%s: account enabled=%v locks=%v; want enabled=%v and no lock", name, acct.Enabled, locks[acct.ID], !wantDisabled)
	}
}
