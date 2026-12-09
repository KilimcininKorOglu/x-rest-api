package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/go-chi/chi/v5"
)

// articleTweetsBody is a UserArticlesTweets reply reduced to the shape x.com
// sent (measured): one tweet carrying an Article, then a bottom cursor.
const articleTweetsBody = `{"data":{"user":{"result":{"timeline":{"timeline":{"instructions":[` +
	`{"type":"TimelineAddEntries","entries":[` +
	`{"entryId":"tweet-31","content":{"entryType":"TimelineTimelineItem","itemContent":{"itemType":"TimelineTweet",` +
	`"tweet_results":{"result":{"__typename":"Tweet","rest_id":"31",` +
	`"core":{"user_results":{"result":{"__typename":"User","rest_id":"12","core":{"screen_name":"alice","name":"Alice"},"legacy":{}}}},` +
	`"legacy":{"full_text":"https://t.co/example","id_str":"31","user_id_str":"12","conversation_id_str":"31"},` +
	`"article":{"article_results":{"result":{"rest_id":"41","title":"Example title","preview_text":"Example preview"}}}}}}}},` +
	`{"entryId":"cursor-bottom-1","content":{"entryType":"TimelineTimelineCursor","cursorType":"Bottom","value":"next-1"}}` +
	`]}]}}}}}}`

// serveArticleTweets sends url to the /v1/users/{handle}/article-tweets handler
// taken from v1Routes, so the test covers the route's own wiring.
func serveArticleTweets(t *testing.T, rec *opRecorder, url string, hdr ...string) *httptest.ResponseRecorder {
	t.Helper()
	s := rawServer(t, rec)
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Path == "/v1/users/{handle}/article-tweets" {
			router.Get(rt.Path, rt.Handler)
		}
	}
	req := apiReq(http.MethodGet, url, hdr...)
	req.Header.Set("X-Account", "alice")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// TestArticleTweetsRoute checks /v1/users/{handle}/article-tweets reads the
// profile Articles tab (UserArticlesTweets) for the given user and returns its
// tweets with the Article each one carries.
func TestArticleTweetsRoute(t *testing.T) {
	rec := &opRecorder{t: t, body: articleTweetsBody}
	w := serveArticleTweets(t, rec, "/v1/users/12/article-tweets", "X-Count", "1")
	checkArticleTweet(t, w)
	// includePromotedContent is true because the x.com client's
	// fetchUserArticlesTweets sends it so.
	if len(rec.ops) == 0 || rec.ops[0] != "UserArticlesTweets" || rec.vars[0]["userId"] != "12" ||
		rec.vars[0]["includePromotedContent"] != true {
		t.Errorf("ops %v vars %v; want UserArticlesTweets with userId 12, includePromotedContent true", rec.ops, rec.vars)
	}
}

// checkArticleTweet asserts the answer is tweet 31 carrying Article 41.
func checkArticleTweet(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	var got struct {
		Data []struct {
			RestID  string `json:"rest_id"`
			Article *struct {
				RestID string `json:"rest_id"`
				Title  string `json:"title"`
			} `json:"article"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status %d body %s (decode: %v)", w.Code, w.Body.String(), err)
	}
	var seen []string
	for _, tw := range got.Data {
		article := "none"
		if tw.Article != nil {
			article = tw.Article.RestID + " " + tw.Article.Title
		}
		seen = append(seen, tw.RestID+": "+article)
	}
	if want := []string{"31: 41 Example title"}; !slices.Equal(seen, want) {
		t.Errorf("tweets %q; want %q", seen, want)
	}
}

// TestArticleTweetsRouteRaw checks the raw media type returns x.com's reply for
// the same op and user.
func TestArticleTweetsRouteRaw(t *testing.T) {
	rec := &opRecorder{t: t}
	url := "/v1/users/12/article-tweets"
	w := serveArticleTweets(t, rec, url, "Accept", mediaRaw, "X-Count", "1")
	checkRawReply(t, url, w, rec, "UserArticlesTweets", map[string]any{"userId": "12"})
}
