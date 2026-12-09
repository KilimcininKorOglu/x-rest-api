package xapi

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// synPageFake answers every request with status and body and records the URL
// and accept header of each request.
type synPageFake struct {
	tls_client.HttpClient
	status int
	body   string
	header fhttp.Header
	urls   []string
	accept string
}

func (f *synPageFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	f.urls = append(f.urls, req.URL.String())
	if v := req.Header["accept"]; len(v) == 1 {
		f.accept = v[0]
	}
	h := fhttp.Header{}
	maps.Copy(h, f.header)
	return &fhttp.Response{StatusCode: f.status, Header: h, Body: io.NopCloser(strings.NewReader(f.body))}, nil
}

// synLimitHeader is the rate-limit header x.com sends with the page: requests
// left in the window and the window's reset as a Unix time.
func synLimitHeader(remaining string, reset time.Time) fhttp.Header {
	return fhttp.Header{
		"X-Rate-Limit-Limit":     {"30"},
		"X-Rate-Limit-Remaining": {remaining},
		"X-Rate-Limit-Reset":     {strconv.FormatInt(reset.Unix(), 10)},
	}
}

// synPage wraps pageProps JSON in the page's __NEXT_DATA__ script.
func synPage(pageProps string) string {
	return `<html><body><div id="__next"></div><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":` +
		pageProps + `},"page":"/timeline-profile/screen-name/[screenName]"}</script></body></html>`
}

// synAlice is a page with the shapes the live page sends (measured): a tweet in
// the GraphQL legacy shape with a nested user, media, a card whose
// binding_values are keyed by name, a quote tweet with the full quoted tweet,
// the logged-out viewer's favorited/retweeted, and an entry that is not a tweet.
var synAlice = synPage(`{"headerProps":{"screenName":"alice"},"latest_tweet_id":"11","timeline":{"entries":[
 {"type":"tweet","entry_id":"tweet-11","sort_index":"3","content":{"tweet":{"id":0,"id_str":"11",
  "conversation_id_str":"11","created_at":"Wed Sep 11 19:31:57 +0000 2024","full_text":"hello #golang",
  "lang":"en","favorite_count":5,"retweet_count":2,"reply_count":1,"quote_count":3,
  "favorited":false,"retweeted":false,"possibly_sensitive":true,
  "entities":{"hashtags":[{"text":"golang","indices":[6,13]}],"urls":[],"user_mentions":[]},
  "extended_entities":{"media":[{"type":"photo","id_str":"21","media_url_https":"https://pbs.twimg.com/media/a.jpg"}]},
  "card":{"name":"summary","url":"https://t.co/abc","binding_values":{"title":{"type":"STRING","string_value":"Example"}}},
  "user":{"id_str":"1","screen_name":"alice","name":"Alice"}}}},
 {"type":"tweet","entry_id":"tweet-12","sort_index":"2","content":{"tweet":{"id":0,"id_str":"12",
  "full_text":"look at this","is_quote_status":true,"quoted_status_id_str":"13","favorited":false,"retweeted":false,
  "quoted_status":{"id":0,"id_str":"13","full_text":"original","favorited":false,"retweeted":false,
   "user":{"id_str":"2","screen_name":"bob","name":"Bob"}},
  "user":{"id_str":"1","screen_name":"alice","name":"Alice"}}}},
 {"type":"other","entry_id":"other-1","sort_index":"1","content":{"tweet":{"id_str":"99","full_text":"skip",
  "user":{"id_str":"3","screen_name":"carol","name":"Carol"}}}}
]}}`)

// TestSyndicationProfileReadsPageTweets checks the page tweets come out as the
// shared Tweet model in page order: fields, media, card and the quoted tweet
// are read, an entry that is not a tweet is left out, and the logged-out
// viewer's flags are dropped, because they describe no account of the caller.
func TestSyndicationProfileReadsPageTweets(t *testing.T) {
	f := &synPageFake{status: 200, body: synAlice}
	got, err := NewSessionWithClient(f, "pinned").SyndicationProfile("alice")
	if err != nil {
		t.Fatalf("SyndicationProfile: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d tweets, want 2 (the non-tweet entry left out)", len(got))
	}
	a, b := got[0], got[1]
	checkFields(t, []fieldCheck{
		{"a.RestID", a.RestID, "11"},
		{"a.AuthorID", a.AuthorID, "1"},
		{"a.UserScreenName", a.UserScreenName, "alice"},
		{"a.UserName", a.UserName, "Alice"},
		{"a.Text", a.Text, "hello #golang"},
		{"a.CreatedAt", a.CreatedAt, "Wed Sep 11 19:31:57 +0000 2024"},
		{"a.LikeCount", a.LikeCount, 5},
		{"a.RetweetCount", a.RetweetCount, 2},
		{"a.ReplyCount", a.ReplyCount, 1},
		{"a.QuoteCount", a.QuoteCount, 3},
		{"a.Hashtags", strings.Join(a.Hashtags, ","), "golang"},
		{"a.URL", a.URL, "https://x.com/alice/status/11"},
		{"a.PossiblySensitive", a.PossiblySensitive != nil && *a.PossiblySensitive, true},
		{"a.ViewerLiked", a.ViewerLiked == nil, true},
		{"a.ViewerRetweeted", a.ViewerRetweeted == nil, true},
		{"b.RestID", b.RestID, "12"},
		{"b.IsQuote", b.IsQuote, true},
	})
	checkSynExtras(t, a, b)
	if len(f.urls) != 1 || f.urls[0] != "https://syndication.twitter.com/srv/timeline-profile/screen-name/alice" || f.accept != "text/html" {
		t.Errorf("requests %v accept %q; want one GET of the alice profile page asking for text/html", f.urls, f.accept)
	}
}

// checkSynExtras checks the media and card of a and the quoted tweet of b.
func checkSynExtras(t *testing.T, a, b Tweet) {
	t.Helper()
	if a.Media == nil || len(a.Media.Photos) != 1 || a.Media.Photos[0].URL != "https://pbs.twimg.com/media/a.jpg" {
		t.Errorf("a.Media = %+v, want one photo https://pbs.twimg.com/media/a.jpg", a.Media)
	}
	if a.Card == nil || a.Card.Type != "summary" || a.Card.Title != "Example" {
		t.Errorf("a.Card = %+v, want summary titled Example", a.Card)
	}
	q := b.Quoted
	if q == nil {
		t.Fatal("b.Quoted = nil, want tweet 13")
	}
	checkFields(t, []fieldCheck{
		{"q.RestID", q.RestID, "13"},
		{"q.UserScreenName", q.UserScreenName, "bob"},
		{"q.Text", q.Text, "original"},
		{"q.ViewerLiked", q.ViewerLiked == nil, true},
	})
}

// TestSyndicationProfileUnknownHandle checks a page without headerProps, which
// x.com serves with 200 for a handle it has no profile page for (measured), is
// ErrUserNotFound and not an empty list.
func TestSyndicationProfileUnknownHandle(t *testing.T) {
	f := &synPageFake{status: 200, body: synPage(`{"lang":"en","timeline":{"entries":[]}}`)}
	got, err := NewSessionWithClient(f, "pinned").SyndicationProfile("nobody")
	if !errors.Is(err, ErrUserNotFound) {
		t.Fatalf("SyndicationProfile = %v, %v; want ErrUserNotFound", got, err)
	}
}

// TestSyndicationProfileRejectsBadHandle checks a value that is not an x.com
// handle is ErrBadInput and never reaches x.com, because the handle goes into
// the URL path.
func TestSyndicationProfileRejectsBadHandle(t *testing.T) {
	for _, h := range []string{"", "a/b", "../alice", "alice?x=1", "alice#x", "a b", "%2Fx", "abcdefghijklmnop", "alice\n"} {
		f := &synPageFake{status: 200, body: synAlice}
		got, err := NewSessionWithClient(f, "pinned").SyndicationProfile(h)
		if !errors.Is(err, ErrBadInput) {
			t.Errorf("SyndicationProfile(%q) = %v, %v; want ErrBadInput", h, got, err)
		}
		if len(f.urls) != 0 {
			t.Errorf("SyndicationProfile(%q) sent %v; want no request", h, f.urls)
		}
	}
}

// TestSyndicationProfileKeepsRefusalStatus checks x.com's refusal, 429 "Rate
// limit exceeded" once 30 requests in 15 minutes are spent (measured), comes
// back as an UpstreamError with that status, so the route can pass it on.
func TestSyndicationProfileKeepsRefusalStatus(t *testing.T) {
	f := &synPageFake{status: 429, body: "Rate limit exceeded\n"}
	got, err := NewSessionWithClient(f, "pinned").SyndicationProfile("alice")
	up, ok := errors.AsType[*UpstreamError](err)
	if !ok || up.Status != 429 {
		t.Fatalf("SyndicationProfile = %v, %v; want an UpstreamError with status 429", got, err)
	}
}

// TestSyndicationProfileWaitsForResetAfterRefusal checks that after x.com
// refuses with 429 and a reset time, the next call sends no request and is a
// 429 whose RetryAfter runs to that reset, because a request sent while refused
// may keep the refusal going (measured: each refused request got a new reset).
func TestSyndicationProfileWaitsForResetAfterRefusal(t *testing.T) {
	reset := time.Now().Add(10 * time.Minute)
	f := &synPageFake{status: 429, body: "Rate limit exceeded\n", header: synLimitHeader("0", reset)}
	s := NewSessionWithClient(f, "pinned")
	for i := range 2 {
		_, err := s.SyndicationProfile("alice")
		checkSynWait(t, err, 10*time.Minute)
		if len(f.urls) != 1 {
			t.Fatalf("call %d: %d requests to x.com, want 1 (no request before the reset)", i+1, len(f.urls))
		}
	}
}

// checkSynWait checks err is a 429 UpstreamError whose RetryAfter is more than
// a minute short of want at most and not over it.
func checkSynWait(t *testing.T, err error, want time.Duration) {
	t.Helper()
	up, ok := errors.AsType[*UpstreamError](err)
	if !ok || up.Status != 429 || up.RetryAfter <= want-time.Minute || up.RetryAfter > want {
		t.Fatalf("err = %v (%+v); want a 429 UpstreamError with RetryAfter about %v", err, up, want)
	}
}

// TestSyndicationProfileWaitsAfterLastRequest checks that a page served with no
// request left in the window is returned, and the next call waits for the
// reset without asking x.com, which would refuse it.
func TestSyndicationProfileWaitsAfterLastRequest(t *testing.T) {
	f := &synPageFake{status: 200, body: synAlice, header: synLimitHeader("0", time.Now().Add(5*time.Minute))}
	s := NewSessionWithClient(f, "pinned")
	if got, err := s.SyndicationProfile("alice"); err != nil || len(got) != 2 {
		t.Fatalf("first call = %d tweets, %v; want the page's 2 tweets", len(got), err)
	}
	_, err := s.SyndicationProfile("alice")
	checkSynWait(t, err, 5*time.Minute)
	if len(f.urls) != 1 {
		t.Fatalf("%d requests to x.com, want 1", len(f.urls))
	}
}

// TestSyndicationProfileWaitsOneWindowWithoutReset checks a 429 with no usable
// reset time waits one 15-minute window, the page's measured window.
func TestSyndicationProfileWaitsOneWindowWithoutReset(t *testing.T) {
	for _, reset := range []string{"", "soon", "1"} {
		f := &synPageFake{status: 429, body: "Rate limit exceeded\n", header: fhttp.Header{"X-Rate-Limit-Reset": {reset}}}
		_, err := NewSessionWithClient(f, "pinned").SyndicationProfile("alice")
		checkSynWait(t, err, 15*time.Minute)
	}
}

// TestSyndicationProfileAsksWhileRequestsLeft checks a page served with requests
// left in the window sets no wait: the next call asks x.com again.
func TestSyndicationProfileAsksWhileRequestsLeft(t *testing.T) {
	f := &synPageFake{status: 200, body: synAlice, header: synLimitHeader("5", time.Now().Add(5*time.Minute))}
	s := NewSessionWithClient(f, "pinned")
	for i := range 2 {
		if _, err := s.SyndicationProfile("alice"); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	if len(f.urls) != 2 {
		t.Fatalf("%d requests to x.com, want 2", len(f.urls))
	}
}

// TestSyndicationProfileUsesPageClient checks the page is read through the
// session's syndication client, not the shared client: x.com refused the shared
// HTTP/2 client while it served the page over HTTP/1.1 (measured).
func TestSyndicationProfileUsesPageClient(t *testing.T) {
	shared := &synPageFake{status: 429, body: "Rate limit exceeded\n"}
	page := &synPageFake{status: 200, body: synAlice}
	s := &Session{client: shared, syn: page}
	if _, err := s.SyndicationProfile("alice"); err != nil {
		t.Fatalf("SyndicationProfile: %v", err)
	}
	if len(shared.urls) != 0 || len(page.urls) != 1 {
		t.Fatalf("shared client got %v, page client got %v; want one request on the page client only", shared.urls, page.urls)
	}
}

// TestSynClientOptionsSpeakHTTP1 checks the syndication client options make a
// client that talks HTTP/1.1 to a server that offers HTTP/2, while the shared
// options talk HTTP/2 to the same server.
func TestSynClientOptionsSpeakHTTP1(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, r.ProtoMajor)
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	for _, tc := range []struct {
		name string
		opts []tls_client.HttpClientOption
		want string
	}{
		{"syndication", synClientOptions(defaultProfile, ""), "1"},
		{"shared", clientOptions(defaultProfile, ""), "2"},
	} {
		if got := protoOf(t, srv.URL, tc.opts); got != tc.want {
			t.Errorf("%s client spoke HTTP/%s, want HTTP/%s", tc.name, got, tc.want)
		}
	}
}

// protoOf sends one GET to url through a client built from opts (certificate
// checks off for the test server) and returns the HTTP major version the
// server saw.
func protoOf(t *testing.T, url string, opts []tls_client.HttpClientOption) string {
	t.Helper()
	c, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), append(opts, tls_client.WithInsecureSkipVerify())...)
	if err != nil {
		t.Fatalf("client: %v", err)
	}
	req, err := fhttp.NewRequest(fhttp.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	body, err := readBody(resp.Body)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return string(body)
}

// TestSyndicationProfileRefusesPageWithoutData checks a 200 page without the
// __NEXT_DATA__ script is an error that is neither "not found" nor "bad
// input", so a changed page never reads as an unknown handle.
func TestSyndicationProfileRefusesPageWithoutData(t *testing.T) {
	f := &synPageFake{status: 200, body: "<html><body>Something went wrong</body></html>"}
	got, err := NewSessionWithClient(f, "pinned").SyndicationProfile("alice")
	if err == nil || errors.Is(err, ErrUserNotFound) || errors.Is(err, ErrBadInput) {
		t.Fatalf("SyndicationProfile = %v, %v; want a plain error", got, err)
	}
}
