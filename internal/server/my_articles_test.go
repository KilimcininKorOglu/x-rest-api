package server

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// viewerBody is x.com's Viewer reply for an account whose user id is 77.
const viewerBody = `{"data":{"viewer":{"user_results":{"result":{"__typename":"User","rest_id":"77",` +
	`"core":{"screen_name":"alice","name":"Alice"},"legacy":{"screen_name":"alice","name":"Alice"}}}}}}`

// serveGet mounts the GET row with pattern on a fresh router of a server whose
// only account is alice, and serves url with the headers hdr.
func serveGet(t *testing.T, rec *opRecorder, pattern, url string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	router := chi.NewRouter()
	for _, rt := range rawServer(t, rec).v1Routes() {
		if rt.Method == http.MethodGet && rt.Path == pattern {
			router.Get(rt.Path, rt.Handler)
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, apiReq(http.MethodGet, url, hdr...))
	return w
}

// TestMyArticlesReadTheAccountsOwnArticles checks /v1/me/articles reads the
// published and /v1/me/articles/drafts the draft Articles of the account's own
// user id, which comes from x.com's Viewer reply: ArticleEntitiesSlice returns
// only the signed-in account's own Articles, so no other id may be sent.
func TestMyArticlesReadTheAccountsOwnArticles(t *testing.T) {
	cases := []struct{ path, lifecycle string }{
		{"/v1/me/articles", "Published"},
		{"/v1/me/articles/drafts", "Draft"},
	}
	for _, tc := range cases {
		for _, accept := range []string{"application/json", mediaRaw} {
			rec := &opRecorder{t: t, byOp: map[string]string{"Viewer": viewerBody}}
			w := serveGet(t, rec, tc.path, tc.path, "Accept", accept, "X-Account", "alice")
			last := len(rec.ops) - 1
			if w.Code != http.StatusOK || last < 1 || rec.ops[0] != "Viewer" || rec.ops[last] != "ArticleEntitiesSlice" {
				t.Errorf("%s (%s): status %d ops %v; want 200, Viewer first and ArticleEntitiesSlice last", tc.path, accept, w.Code, rec.ops)
				continue
			}
			if v := rec.vars[last]; v["userId"] != "77" || v["lifecycle"] != tc.lifecycle {
				t.Errorf("%s (%s): variables %v; want userId 77 and lifecycle %s", tc.path, accept, v, tc.lifecycle)
			}
		}
	}
}

// TestListBySlugReadsOwnerAndSlugFromThePath checks /v1/users/{handle}/lists/{slug}
// sends the owner's handle and the slug, decoded once, to ListBySlug. An
// escaped slash makes Go keep the raw path, so chi hands over the escaped
// value and the handler decodes it.
func TestListBySlugReadsOwnerAndSlugFromThePath(t *testing.T) {
	cases := []struct{ url, slug string }{
		{"/v1/users/alice/lists/news", "news"},
		{"/v1/users/alice/lists/a%2Fb", "a/b"},
	}
	for _, tc := range cases {
		rec := &opRecorder{t: t}
		serveGet(t, rec, "/v1/users/{handle}/lists/{slug}", tc.url, "X-Account", "alice")
		if len(rec.ops) != 1 || rec.ops[0] != "ListBySlug" {
			t.Errorf("%s: ops %v; want one ListBySlug", tc.url, rec.ops)
			continue
		}
		if v := rec.vars[0]; v["screenName"] != "alice" || v["listSlug"] != tc.slug {
			t.Errorf("%s: variables %v; want screenName alice and listSlug %q", tc.url, v, tc.slug)
		}
	}
}
