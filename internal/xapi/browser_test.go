package xapi

import (
	"bytes"
	"io"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// Expected values below come from Chrome 158, measured against a header echo
// (tls.peet.ws) on macOS, and from Chromium's brand list code
// (components/embedder_support/user_agent_utils.cc), worked out by hand.

const chrome158Mac = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36"

// brands154 is Chrome 154's sec-ch-ua: GREASE characters 154%11=0 (" ") and
// 155%11=1 ("("), GREASE version 154%3=1 ("99"), order 154%6=4 ({2,0,1}).
const brands154 = `"Chromium";v="154", "Google Chrome";v="154", "Not A(Brand";v="99"`

// brands158 is the sec-ch-ua Chrome 158 sent; defaultUA names Chrome 158.
const brands158 = `"Chromium";v="158", "Not.A/Brand";v="24", "Google Chrome";v="158"`

// TestBrandListMatchesChrome checks sec-ch-ua against the value Chrome 158 sent
// and the values Chromium's algorithm gives for 154 and 156, which cover three
// of its six brand orders.
func TestBrandListMatchesChrome(t *testing.T) {
	want := map[int]string{
		158: brands158,
		154: brands154,
		// 156%11=2 (":"), 157%11=3 ("-"), 156%3=0 ("8"), order 156%6=0 ({0,1,2}).
		156: `"Not:A-Brand";v="8", "Chromium";v="156", "Google Chrome";v="156"`,
	}
	for major, w := range want {
		if got := brandList(major); got != w {
			t.Errorf("brandList(%d) = %s, want %s", major, got, w)
		}
	}
}

// TestChromeHintsFollowUserAgent checks the client hints name the Chrome
// version and platform of the User-Agent, and that a User-Agent of another
// browser, or of a platform Chrome hints cannot name, gets none, so the hints
// never contradict the User-Agent.
func TestChromeHintsFollowUserAgent(t *testing.T) {
	cases := []struct {
		name, ua string
		want     clientHints
		ok       bool
	}{
		{"default windows", defaultUA, clientHints{brands158, "?0", `"Windows"`}, true},
		{"chrome 154 windows", strings.Replace(defaultUA, "Chrome/158.", "Chrome/154.", 1), clientHints{brands154, "?0", `"Windows"`}, true},
		{"measured mac", chrome158Mac, clientHints{brands158, "?0", `"macOS"`}, true},
		{"android phone", "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) " +
			"Chrome/158.0.0.0 Mobile Safari/537.36", clientHints{brands158, "?1", `"Android"`}, true},
		{"android tablet", "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) " +
			"Chrome/158.0.0.0 Safari/537.36", clientHints{brands158, "?0", `"Android"`}, true},
		{"linux", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) " +
			"Chrome/158.0.0.0 Safari/537.36", clientHints{brands158, "?0", `"Linux"`}, true},
		{"firefox", "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:140.0) Gecko/20100101 Firefox/140.0", clientHints{}, false},
		{"edge", defaultUA + " Edg/154.0.0.0", clientHints{}, false},
		{"opera", defaultUA + " OPR/120.0.0.0", clientHints{}, false},
		{"edge android", "Mozilla/5.0 (Linux; Android 10; K) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/158.0.0.0 Mobile Safari/537.36 EdgA/158.0.0.0", clientHints{}, false},
		{"unknown platform", "Mozilla/5.0 (PlayStation 5) AppleWebKit/537.36 (KHTML, like Gecko) " +
			"Chrome/158.0.0.0 Safari/537.36", clientHints{}, false},
		{"empty", "", clientHints{}, false},
	}
	for _, c := range cases {
		got, ok := chromeHints(c.ua)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: chromeHints = %+v, %v; want %+v, %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

// TestFetchSiteFollowsHost checks Sec-Fetch-Site for a request the
// https://x.com page sends: same-origin to x.com itself, same-site to another
// https x.com host, and cross-site to an http URL or a host outside x.com,
// including look-alike hosts.
func TestFetchSiteFollowsHost(t *testing.T) {
	want := map[string]string{
		"https://x.com/i/api/graphql/q/Op":        "same-origin",
		"https://api.x.com/1.1/guest/activate":    "same-site",
		"https://upload.x.com/i/media/upload":     "same-site",
		"https://x.com:8443/i/api/graphql/q/Op":   "same-site",
		"http://x.com/i/api/graphql/q/Op":         "cross-site",
		"http://api.x.com/1.1/guest/activate":     "cross-site",
		"https://example.com/":                    "cross-site",
		"https://x.com.example.com/i/api/graphql": "cross-site",
		"https://notx.com/i/api/graphql":          "cross-site",
	}
	for raw, w := range want {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := fetchSite(u); got != w {
			t.Errorf("fetchSite(%s) = %s, want %s", raw, got, w)
		}
	}
}

// headerRecorder records every request and answers each with an empty JSON
// object.
type headerRecorder struct {
	tls_client.HttpClient
	reqs []*http.Request
}

func (r *headerRecorder) Do(req *http.Request) (*http.Response, error) {
	r.reqs = append(r.reqs, req)
	body := `{"data":{"ok":true}}`
	if strings.HasSuffix(req.URL.Path, "/guest/activate.json") {
		body = `{"guest_token":"7"}`
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// recorderSession is a session with User-Agent ua whose requests all go to a
// headerRecorder.
func recorderSession(ua string) (*Session, *headerRecorder) {
	rec := &headerRecorder{}
	s := NewSessionWithClient(rec, "pinned")
	s.userAgent = ua
	return s, rec
}

// wireOrder returns the names of the headers in h in the order fhttp writes
// them, which is the order h's HeaderOrderKey gives. A header that key does not
// list fails the test, because fhttp would write it outside Chrome's order.
func wireOrder(t *testing.T, h http.Header) []string {
	t.Helper()
	var names []string
	for _, name := range h[http.HeaderOrderKey] {
		if len(h[name]) > 0 {
			names = append(names, name)
		}
	}
	for name := range h {
		if name != http.HeaderOrderKey && !slices.Contains(h[http.HeaderOrderKey], name) {
			t.Errorf("header %q is outside the order key", name)
		}
	}
	return names
}

// checkHeaders fails the test for every header in want whose value in h
// differs; an empty want value means the header must be absent, so a header
// sent with an empty value fails too.
func checkHeaders(t *testing.T, label string, h http.Header, want map[string]string) {
	t.Helper()
	for name, w := range want {
		if w == "" && len(h[name]) > 0 {
			t.Errorf("%s: %s = %q, want no such header", label, name, h[name])
			continue
		}
		if got := strings.Join(h[name], "|"); w != "" && got != w {
			t.Errorf("%s: %s = %q, want %q", label, name, got, w)
		}
	}
}

// sendAccountRequest sends one account request through XClient.do and returns
// the headers it went out with.
func sendAccountRequest(t *testing.T, ua, method, rawURL string) http.Header {
	t.Helper()
	s, rec := recorderSession(ua)
	c := NewClientFor(s, Account{Label: "alice", AuthToken: "tok", CT0: "csrf"})
	var body io.Reader
	if method == http.MethodPost {
		body = bytes.NewReader([]byte(`{}`))
	}
	req, err := http.NewRequest(method, rawURL, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header = s.headers(c.acct, "en", "tx1")
	if _, err := c.doRaw("Op", req); err != nil {
		t.Fatal(err)
	}
	if len(rec.reqs) != 1 {
		t.Fatalf("sent %d requests, want 1", len(rec.reqs))
	}
	return rec.reqs[0].Header
}

// TestAccountRequestCarriesChromeFetchHeaders checks an account request goes
// out with the headers Chrome 158 adds to a fetch() of the x.com page, with
// Sec-Fetch-Site for its host, no Origin on a same-origin GET (Chrome sent
// none there and sent one on POST and on api.x.com), and in Chrome's order.
func TestAccountRequestCarriesChromeFetchHeaders(t *testing.T) {
	cases := []struct {
		method, url, site, origin string
	}{
		{http.MethodGet, "https://x.com/i/api/graphql/q/Op", "same-origin", ""},
		{http.MethodPost, "https://x.com/i/api/graphql/q/Op", "same-origin", "https://x.com"},
		{http.MethodGet, "https://api.x.com/1.1/x.json", "same-site", "https://x.com"},
	}
	for _, c := range cases {
		h := sendAccountRequest(t, defaultUA, c.method, c.url)
		checkHeaders(t, c.method+" "+c.url, h, map[string]string{
			"sec-fetch-site": c.site, "sec-fetch-mode": "cors", "sec-fetch-dest": "empty",
			"origin": c.origin, "accept-language": "en-US,en;q=0.9", "priority": "u=1, i",
			"sec-ch-ua": brands158, "sec-ch-ua-mobile": "?0", "sec-ch-ua-platform": `"Windows"`,
		})
	}
	h := sendAccountRequest(t, defaultUA, http.MethodPost, "https://x.com/i/api/graphql/q/Op")
	measured := []string{
		"sec-ch-ua-platform", "authorization", "x-csrf-token", "sec-ch-ua",
		"x-twitter-client-language", "sec-ch-ua-mobile", "x-twitter-active-user",
		"x-client-transaction-id", "x-twitter-auth-type", "user-agent", "content-type",
		"accept", "origin", "sec-fetch-site", "sec-fetch-mode", "sec-fetch-dest",
		"referer", "accept-language", "cookie", "priority",
	}
	if got := wireOrder(t, h); !reflect.DeepEqual(got, measured) {
		t.Errorf("order = %v\nwant    %v", got, measured)
	}
}

// TestNonChromeUserAgentSendsNoClientHints checks a request whose User-Agent
// names another browser carries no sec-ch-ua headers, which would contradict
// it, but still carries the fetch metadata every browser sends.
func TestNonChromeUserAgentSendsNoClientHints(t *testing.T) {
	firefox := "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:140.0) Gecko/20100101 Firefox/140.0"
	h := sendAccountRequest(t, firefox, http.MethodGet, "https://x.com/i/api/graphql/q/Op")
	checkHeaders(t, "firefox", h, map[string]string{
		"sec-ch-ua": "", "sec-ch-ua-mobile": "", "sec-ch-ua-platform": "",
		"sec-fetch-site": "same-origin", "user-agent": firefox,
	})
}

// TestGuestRequestsCarryChromeFetchHeaders checks both guest requests, the
// token activation on api.x.com and the GraphQL read on x.com, carry Chrome's
// fetch headers for their host and the guest token in Chrome's order.
func TestGuestRequestsCarryChromeFetchHeaders(t *testing.T) {
	s, rec := recorderSession(defaultUA)
	if _, err := s.callGuest("UserByScreenName", map[string]any{"screen_name": "alice"}); err != nil {
		t.Fatal(err)
	}
	if len(rec.reqs) != 2 {
		t.Fatalf("sent %d requests, want 2 (activate, read)", len(rec.reqs))
	}
	common := map[string]string{
		"sec-fetch-mode": "cors", "sec-fetch-dest": "empty", "priority": "u=1, i",
		"sec-ch-ua": brands158, "sec-ch-ua-platform": `"Windows"`,
	}
	checkHeaders(t, "activate", rec.reqs[0].Header, common)
	checkHeaders(t, "activate", rec.reqs[0].Header, map[string]string{"sec-fetch-site": "same-site"})
	read := rec.reqs[1].Header
	checkHeaders(t, "read", read, common)
	checkHeaders(t, "read", read, map[string]string{"sec-fetch-site": "same-origin", "x-guest-token": "7", "origin": ""})
	measured := []string{
		"sec-ch-ua-platform", "authorization", "sec-ch-ua", "x-twitter-client-language",
		"sec-ch-ua-mobile", "x-twitter-active-user", "x-guest-token", "user-agent",
		"content-type", "accept", "sec-fetch-site", "sec-fetch-mode", "sec-fetch-dest",
		"referer", "accept-language", "priority",
	}
	if got := wireOrder(t, read); !reflect.DeepEqual(got, measured) {
		t.Errorf("order = %v\nwant    %v", got, measured)
	}
}

// TestPageLoadCarriesNavigationHeaders checks the web client page loads with
// the headers Chrome 158 sent for a page typed into the address bar, in its
// order, with the cookie only when one is given.
func TestPageLoadCarriesNavigationHeaders(t *testing.T) {
	s, seen := pageSession(respondWith(200, "page", nil))
	s.userAgent = defaultUA
	if _, err := s.getPage(t.Context(), jfURL, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.getPage(t.Context(), homeURL, "auth_token=tok; ct0=csrf"); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"sec-fetch-site": "none", "sec-fetch-mode": "navigate", "sec-fetch-user": "?1",
		"sec-fetch-dest": "document", "upgrade-insecure-requests": "1", "priority": "u=0, i",
		"accept": "text/html,application/xhtml+xml,application/xml;q=0.9,image/jxl,image/avif," +
			"image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7",
		"accept-language": "en-US,en;q=0.9", "sec-ch-ua": brands158, "sec-ch-ua-platform": `"Windows"`,
	}
	jf, home := (*seen)[0].Header, (*seen)[1].Header
	checkHeaders(t, "jf", jf, want)
	checkHeaders(t, "jf", jf, map[string]string{"cookie": ""})
	checkHeaders(t, "home", home, map[string]string{"cookie": "auth_token=tok; ct0=csrf"})
	measured := []string{
		"sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform", "upgrade-insecure-requests",
		"user-agent", "accept", "sec-fetch-site", "sec-fetch-mode", "sec-fetch-user",
		"sec-fetch-dest", "accept-language", "cookie", "priority",
	}
	if got := wireOrder(t, home); !reflect.DeepEqual(got, measured) {
		t.Errorf("order = %v\nwant    %v", got, measured)
	}
}
