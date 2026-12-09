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

	tls_client "github.com/bogdanfinn/tls-client"

	fhttp "github.com/bogdanfinn/fhttp"
	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
)

// trendsFake answers each x.com path with a fixed reply and records the
// requested URLs.
type trendsFake struct {
	tls_client.HttpClient
	status int
	body   string
	urls   []*url.URL
}

func (f *trendsFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	f.urls = append(f.urls, req.URL)
	return &fhttp.Response{StatusCode: f.status, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

// placeReply is a trends/place reply in the shape x.com sent live: each query
// percent-encoded with + for a space, tweet_volume null or a number.
const placeReply = `[{"trends":[` +
	`{"name":"\"Acme Day\"","url":"http:\/\/twitter.com\/search?q=%22Acme+Day%22","promoted_content":null,"query":"%22Acme+Day%22","tweet_volume":null},` +
	`{"name":"#Café","url":"http:\/\/twitter.com\/search?q=%23Caf%C3%A9","promoted_content":null,"query":"%23Caf%C3%A9","tweet_volume":1200}],` +
	`"as_of":"2026-01-02T03:04:05Z","created_at":"2026-01-01T00:00:00Z","locations":[{"name":"Example City","woeid":2}]}]`

// sendTrends sends a rotating read (no X-Account) through the /v1 router.
func sendTrends(s *Server, target string) *httptest.ResponseRecorder {
	router := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		router.Method(rt.Method, rt.Path, rt.Handler)
	}
	req, ri := withReqInfo(httptest.NewRequest(http.MethodGet, target, nil))
	ri.apiKey = &store.APIKey{CanWrite: false}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

// trendsData decodes the data member of a /v1 reply.
func trendsData(t *testing.T, w *httptest.ResponseRecorder, out any) {
	t.Helper()
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode reply %s: %v", w.Body, err)
	}
	if err := json.Unmarshal(env.Data, out); err != nil {
		t.Fatalf("decode data %s: %v", env.Data, err)
	}
}

// TestPlaceTrendsDecodesQueries checks GET /v1/trends/locations/{woeid} reads
// x.com's trends/place for that WOEID and returns each query decoded (a quoted
// two-word term and a non-ASCII hashtag), a missing post count as null, the
// place and as_of.
func TestPlaceTrendsDecodesQueries(t *testing.T) {
	fake := &trendsFake{status: 200, body: placeReply}
	s := statusServer(t, fake)
	w := sendTrends(s, "/v1/trends/locations/2")
	if w.Code != http.StatusOK || len(fake.urls) != 1 {
		t.Fatalf("status %d after %d calls (%s); want 200 after 1", w.Code, len(fake.urls), w.Body)
	}
	assertUpstream(t, fake.urls[0], "/i/api/1.1/trends/place.json", url.Values{"id": {"2"}})
	var got map[string]any
	trendsData(t, w, &got)
	want := map[string]any{
		"location": map[string]any{"woeid": float64(2), "name": "Example City"},
		"as_of":    "2026-01-02T03:04:05Z",
		"trends": []any{
			map[string]any{"name": `"Acme Day"`, "query": `"Acme Day"`, "tweet_volume": nil},
			map[string]any{"name": "#Café", "query": "#Café", "tweet_volume": float64(1200)},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("data = %#v\nwant %#v", got, want)
	}
}

// TestPlaceTrendsWithoutHashtags checks /without-hashtags sends x.com
// exclude=hashtags.
func TestPlaceTrendsWithoutHashtags(t *testing.T) {
	fake := &trendsFake{status: 200, body: placeReply}
	s := statusServer(t, fake)
	if w := sendTrends(s, "/v1/trends/locations/1/without-hashtags"); w.Code != http.StatusOK || len(fake.urls) != 1 {
		t.Fatalf("status %d after %d calls; want 200 after 1", w.Code, len(fake.urls))
	}
	assertUpstream(t, fake.urls[0], "/i/api/1.1/trends/place.json", url.Values{"id": {"1"}, "exclude": {"hashtags"}})
}

// assertUpstream checks the path and the whole query of the request x.com got.
func assertUpstream(t *testing.T, u *url.URL, path string, query url.Values) {
	t.Helper()
	if u.Host != "x.com" || u.Path != path || !reflect.DeepEqual(u.Query(), query) {
		t.Errorf("upstream %s; want x.com%s?%s", u, path, query.Encode())
	}
}

// TestPlaceTrendsUnknownWOEIDIsNotFound checks the reply x.com gave live for a
// WOEID it has no trends for (404 code 34), and an empty list, are 404 and
// leave the account enabled and unlocked: the caller named a place x.com does
// not know, and the account did nothing wrong.
func TestPlaceTrendsUnknownWOEIDIsNotFound(t *testing.T) {
	cases := []struct {
		status int
		body   string
	}{
		{404, `{"errors":[{"code":34,"message":"Sorry, that page does not exist."}]}`},
		{200, `[]`},
	}
	for _, c := range cases {
		fake := &trendsFake{status: c.status, body: c.body}
		s := statusServer(t, fake)
		if w := sendTrends(s, "/v1/trends/locations/999999999"); w.Code != http.StatusNotFound || len(fake.urls) != 1 {
			t.Errorf("%s: status %d after %d calls; want 404 after 1", c.body, w.Code, len(fake.urls))
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, c.body)
	}
}

// TestTrendRoutesRefuseBadInput checks a WOEID that is not a number and
// coordinates x.com answers with 400 code 3 get 400, and a path with a
// missing coordinate or a suffix no route has gets 404, all with no call to
// x.com and no change to the account. /v1/trends/locations/closest alone is
// read as the WOEID "closest", which is not a number.
func TestTrendRoutesRefuseBadInput(t *testing.T) {
	cases := []struct {
		target string
		status int
	}{
		{"/v1/trends/locations/abc", 400}, {"/v1/trends/locations/-1", 400},
		{"/v1/trends/locations/1.5", 400}, {"/v1/trends/locations/99999999999999999999", 400},
		{"/v1/trends/locations/abc/without-hashtags", 400}, {"/v1/trends/locations/closest", 400},
		{"/v1/trends/locations/closest/abc/1", 400}, {"/v1/trends/locations/closest/91/1", 400},
		{"/v1/trends/locations/closest/-90.5/1", 400}, {"/v1/trends/locations/closest/1/181", 400},
		{"/v1/trends/locations/closest/1/-180.01", 400}, {"/v1/trends/locations/closest/NaN/1", 400},
		{"/v1/trends/locations/closest/1/Inf", 400},
		{"/v1/trends/locations/1/hashtags", 404}, {"/v1/trends/locations/1/WITHOUT-HASHTAGS", 404},
		{"/v1/trends/locations/closest/1", 404},
	}
	for _, c := range cases {
		fake := &trendsFake{status: 200, body: placeReply}
		s := statusServer(t, fake)
		if w := sendTrends(s, c.target); w.Code != c.status || len(fake.urls) != 0 {
			t.Errorf("%s: status %d after %d calls; want %d after 0", c.target, w.Code, len(fake.urls), c.status)
		}
		assertAccountUntouched(t, s)
		assertNoLocks(t, s, c.target)
	}
}

// locationsReply is a trends/available reply in x.com's shape: worldwide with
// a null countryCode and no parent, and a town under its country.
const locationsReply = `[` +
	`{"name":"Worldwide","placeType":{"code":19,"name":"Supername"},"url":"http:\/\/where.yahooapis.com\/v1\/place\/1","parentid":0,"country":"","woeid":1,"countryCode":null},` +
	`{"name":"Example Town","placeType":{"code":7,"name":"Town"},"url":"http:\/\/where.yahooapis.com\/v1\/place\/2","parentid":23,"country":"Exampleland","woeid":2,"countryCode":"EX"}]`

// wantLocations is locationsReply as /v1 returns it.
var wantLocations = []any{
	map[string]any{"woeid": float64(1), "name": "Worldwide", "place_type": "Supername"},
	map[string]any{"woeid": float64(2), "name": "Example Town", "place_type": "Town", "country": "Exampleland", "country_code": "EX", "parent_id": float64(23)},
}

// TestTrendLocationsMapFields checks GET /v1/trends/locations reads x.com's
// trends/available and maps each place.
func TestTrendLocationsMapFields(t *testing.T) {
	fake := &trendsFake{status: 200, body: locationsReply}
	s := statusServer(t, fake)
	w := sendTrends(s, "/v1/trends/locations")
	if w.Code != http.StatusOK || len(fake.urls) != 1 {
		t.Fatalf("status %d after %d calls (%s); want 200 after 1", w.Code, len(fake.urls), w.Body)
	}
	assertUpstream(t, fake.urls[0], "/i/api/1.1/trends/available.json", url.Values{})
	var got []any
	trendsData(t, w, &got)
	if !reflect.DeepEqual(got, wantLocations) {
		t.Errorf("data = %#v\nwant %#v", got, wantLocations)
	}
}

// TestClosestTrendLocationsSendsCoordinates checks GET
// /v1/trends/locations/closest/{lat}/{long} passes the coordinates to x.com's
// trends/closest, the range ends included, and maps the reply.
func TestClosestTrendLocationsSendsCoordinates(t *testing.T) {
	cases := []struct{ lat, long string }{{"40.5", "-74"}, {"-90", "180"}, {"90", "-180"}}
	for _, c := range cases {
		fake := &trendsFake{status: 200, body: locationsReply}
		s := statusServer(t, fake)
		w := sendTrends(s, "/v1/trends/locations/closest/"+c.lat+"/"+c.long)
		if w.Code != http.StatusOK || len(fake.urls) != 1 {
			t.Fatalf("%s,%s: status %d after %d calls (%s); want 200 after 1", c.lat, c.long, w.Code, len(fake.urls), w.Body)
		}
		assertUpstream(t, fake.urls[0], "/i/api/1.1/trends/closest.json", url.Values{"lat": {c.lat}, "long": {c.long}})
		var got []any
		trendsData(t, w, &got)
		if !reflect.DeepEqual(got, wantLocations) {
			t.Errorf("%s,%s: data = %#v", c.lat, c.long, got)
		}
	}
}
