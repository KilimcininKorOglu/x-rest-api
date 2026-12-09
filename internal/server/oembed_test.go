package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// oembedRouteReply is publish.x.com's reply in the measured shape, with
// synthetic values.
const oembedRouteReply = `{"url":"https://twitter.com/example_user/status/12","author_name":"Example",` +
	`"author_url":"https://twitter.com/example_user","html":"<blockquote class=\"twitter-tweet\"><p>hello</p></blockquote>\n",` +
	`"width":550,"height":null,"type":"rich","cache_age":"3153600000","provider_name":"X",` +
	`"provider_url":"https://twitter.com","version":"1.0"}`

// oembedHost stands in for publish.x.com: it answers every request with status
// and body and records the query of each request.
type oembedHost struct {
	tls_client.HttpClient
	status  int
	body    string
	queries []url.Values
}

func (c *oembedHost) Do(req *fhttp.Request) (*fhttp.Response, error) {
	c.queries = append(c.queries, req.URL.Query())
	return &fhttp.Response{StatusCode: c.status, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(c.body))}, nil
}

// oembedServe sends POST target with body to the oEmbed row of v1Routes on a
// server whose only account is alice and whose publish.x.com is c.
func oembedServe(t *testing.T, c *oembedHost, target, body string) (*httptest.ResponseRecorder, *Server) {
	t.Helper()
	st := openPoolStore(t)
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	if _, err := st.CreateAccount("alice", "token", "ct0", true); err != nil {
		t.Fatalf("create account: %v", err)
	}
	s := NewServer(st, xapi.NewSessionWithClient(c, "pinned"))
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Method == http.MethodPost && rt.Path == "/v1/tweets/{tweetId}/oembed" {
			router.Post(rt.Path, rt.Handler)
		}
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, bodyReq(http.MethodPost, target, body))
	return w, s
}

// TestOEmbedRouteServesEmbed checks the route passes the id and the options to
// x.com and answers x.com's oEmbed reply as data, null height included.
func TestOEmbedRouteServesEmbed(t *testing.T) {
	c := &oembedHost{status: 200, body: oembedRouteReply}
	w, s := oembedServe(t, c, "/v1/tweets/12/oembed", `{"theme":"dark","hide_thread":true,"omit_script":false}`)
	if w.Code != http.StatusOK || len(c.queries) != 1 {
		t.Fatalf("status %d after %d requests, body %s; want 200 after one", w.Code, len(c.queries), w.Body)
	}
	want := url.Values{"url": {"https://x.com/i/status/12"}, "theme": {"dark"}, "hide_thread": {"true"}}
	if !reflect.DeepEqual(c.queries[0], want) {
		t.Errorf("query %v; want %v", c.queries[0], want)
	}
	var got struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode %s: %v", w.Body, err)
	}
	height, hasHeight := got.Data["height"]
	if got.Data["width"] != float64(550) || !hasHeight || height != nil || got.Data["cache_age"] != "3153600000" ||
		!strings.Contains(got.Data["html"].(string), "<p>hello</p>") {
		t.Errorf("data %v; want width 550, height null, cache_age \"3153600000\" and the html", got.Data)
	}
	checkAccountUntouched(t, s)
}

// TestOEmbedRouteErrors checks a value the route cannot pass on is 400 with no
// request to x.com, x.com's answers keep their meaning, and no answer touches
// an account, because the route uses none.
func TestOEmbedRouteErrors(t *testing.T) {
	cases := []struct {
		name, target, body string
		status             int
		want, calls        int
	}{
		{"id not numeric", "/v1/tweets/abc/oembed", ``, 200, http.StatusBadRequest, 0},
		{"id past int64", "/v1/tweets/99999999999999999999/oembed", ``, 200, http.StatusBadRequest, 0},
		{"bad theme", "/v1/tweets/12/oembed", `{"theme":"blue"}`, 200, http.StatusBadRequest, 0},
		{"bad maxwidth", "/v1/tweets/12/oembed", `{"maxwidth":9999}`, 200, http.StatusBadRequest, 0},
		{"maxwidth as text", "/v1/tweets/12/oembed", `{"maxwidth":"300"}`, 200, http.StatusBadRequest, 0},
		{"dnt word", "/v1/tweets/12/oembed", `{"dnt":"yes"}`, 200, http.StatusBadRequest, 0},
		{"hide_media number", "/v1/tweets/12/oembed", `{"hide_media":1}`, 200, http.StatusBadRequest, 0},
		{"unknown option", "/v1/tweets/12/oembed", `{"chrome":"nofooter"}`, 200, http.StatusBadRequest, 0},
		{"broken json", "/v1/tweets/12/oembed", `{"theme":`, 200, http.StatusBadRequest, 0},
		{"too large", "/v1/tweets/12/oembed", `{"lang":"` + strings.Repeat("a", 64<<10) + `"}`, 200, http.StatusBadRequest, 0},
		{"unknown tweet", "/v1/tweets/12/oembed", ``, 404, http.StatusNotFound, 1},
		{"rate limited", "/v1/tweets/12/oembed", `{}`, 429, http.StatusTooManyRequests, 1},
	}
	for _, tc := range cases {
		c := &oembedHost{status: tc.status, body: "<html><body>error</body></html>"}
		if tc.status == 200 {
			c.body = oembedRouteReply
		}
		w, s := oembedServe(t, c, tc.target, tc.body)
		if w.Code != tc.want || len(c.queries) != tc.calls {
			t.Errorf("%s: status %d after %d requests to x.com; want %d after %d", tc.name, w.Code, len(c.queries), tc.want, tc.calls)
		}
		checkAccountUntouched(t, s)
	}
}
