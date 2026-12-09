package xapi

// Headers Chrome adds on its own to the requests the x.com web client makes.
// Every value and both orders below were measured on Chrome 158 against a
// header echo; Chrome orders these headers by its own rule, not by the order
// the page script sets them in.

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	http "github.com/bogdanfinn/fhttp"
)

// acceptLanguage matches the "en" client language every request declares.
const acceptLanguage = "en-US,en;q=0.9"

// navigationAccept is the Accept header of a Chrome page load.
const navigationAccept = "text/html,application/xhtml+xml,application/xml;q=0.9," +
	"image/jxl,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7"

// fetchOrder is the order Chrome writes the headers of a fetch() from the x.com
// page. fhttp adds content-length and accept-encoding itself; listing them
// here puts them where Chrome does.
var fetchOrder = []string{
	"content-length", "sec-ch-ua-platform", "authorization", "x-csrf-token",
	"sec-ch-ua", "x-twitter-client-language", "sec-ch-ua-mobile",
	"x-twitter-active-user", "x-client-transaction-id", "x-guest-token",
	"x-twitter-auth-type", "user-agent", "content-type", "accept", "origin",
	"sec-fetch-site", "sec-fetch-mode", "sec-fetch-dest", "referer",
	"accept-encoding", "accept-language", "cookie", "priority",
}

// navigationOrder is the order Chrome writes the headers of a page load typed
// into the address bar.
var navigationOrder = []string{
	"sec-ch-ua", "sec-ch-ua-mobile", "sec-ch-ua-platform",
	"upgrade-insecure-requests", "user-agent", "accept", "sec-fetch-site",
	"sec-fetch-mode", "sec-fetch-user", "sec-fetch-dest", "accept-encoding",
	"accept-language", "cookie", "priority",
}

// chromeVersion finds the Chrome major version in a User-Agent.
var chromeVersion = regexp.MustCompile(`\bChrome/(\d{1,4})\.`)

// otherChromium marks a User-Agent of a browser built on Chromium that is not
// Chrome; its client hints name another brand, so none are sent for it.
var otherChromium = []string{"Edg/", "EdgA/", "OPR/", "SamsungBrowser/", "YaBrowser/"}

// clientHints are the sec-ch-ua headers Chrome sends by default.
type clientHints struct {
	brands, mobile, platform string
}

// chromeHints returns the client hints of the Chrome a User-Agent names. It
// reports false for any other browser and for a platform it cannot tell, so a
// request never carries hints that contradict its User-Agent.
func chromeHints(ua string) (clientHints, bool) {
	m := chromeVersion.FindStringSubmatch(ua)
	if m == nil {
		return clientHints{}, false
	}
	for _, mark := range otherChromium {
		if strings.Contains(ua, mark) {
			return clientHints{}, false
		}
	}
	platform, mobile, ok := uaPlatform(ua)
	if !ok {
		return clientHints{}, false
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return clientHints{}, false
	}
	return clientHints{brands: brandList(major), mobile: mobile, platform: `"` + platform + `"`}, true
}

// uaPlatform returns the sec-ch-ua-platform value and the sec-ch-ua-mobile
// value of a User-Agent. Android is checked before Linux, because an Android
// User-Agent names both.
func uaPlatform(ua string) (platform, mobile string, ok bool) {
	switch {
	case strings.Contains(ua, "Android"):
		if strings.Contains(ua, "Mobile") {
			return "Android", "?1", true
		}
		return "Android", "?0", true
	case strings.Contains(ua, "CrOS"):
		return "Chrome OS", "?0", true
	case strings.Contains(ua, "Windows"):
		return "Windows", "?0", true
	case strings.Contains(ua, "Macintosh"):
		return "macOS", "?0", true
	case strings.Contains(ua, "Linux"):
		return "Linux", "?0", true
	}
	return "", "", false
}

// brandList builds the sec-ch-ua value of Chrome major, the way Chromium does
// (components/embedder_support/user_agent_utils.cc): a GREASE brand whose
// characters and version follow from the major version, Chromium and Google
// Chrome, put in an order that also follows from the major version.
func brandList(major int) string {
	greaseChars := []string{" ", "(", ":", "-", ".", "/", ")", ";", "=", "?", "_"}
	greaseVersions := []string{"8", "99", "24"}
	orders := [6][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}
	v := strconv.Itoa(major)
	brands := [3]string{
		fmt.Sprintf(`"Not%sA%sBrand";v="%s"`, greaseChars[major%len(greaseChars)],
			greaseChars[(major+1)%len(greaseChars)], greaseVersions[major%len(greaseVersions)]),
		`"Chromium";v="` + v + `"`,
		`"Google Chrome";v="` + v + `"`,
	}
	var out [3]string
	for i, pos := range orders[major%len(orders)] {
		out[pos] = brands[i]
	}
	return strings.Join(out[:], ", ")
}

// setClientHints adds the session's client hints to h when its User-Agent is
// Chrome.
func (s *Session) setClientHints(h http.Header) {
	ch, ok := chromeHints(s.userAgent)
	if !ok {
		return
	}
	h["sec-ch-ua"] = []string{ch.brands}
	h["sec-ch-ua-mobile"] = []string{ch.mobile}
	h["sec-ch-ua-platform"] = []string{ch.platform}
}

// fetchSite returns the Sec-Fetch-Site value of a request the https://x.com
// page sends to u: same-origin on x.com itself, same-site on another https
// x.com host (api.x.com, upload.x.com) and cross-site elsewhere. Chrome
// compares sites with their scheme, so an http URL is cross-site.
func fetchSite(u *url.URL) string {
	host := u.Hostname()
	switch {
	case u.Scheme != "https":
		return "cross-site"
	case host == "x.com" && u.Port() == "":
		return "same-origin"
	case host == "x.com" || strings.HasSuffix(host, ".x.com"):
		return "same-site"
	}
	return "cross-site"
}

// setFetchHeaders adds to req the headers Chrome adds to a fetch() of the x.com
// page: the fetch metadata for req's host, accept-language, priority and the
// client hints. Chrome sends no Origin on a same-origin GET or HEAD, so it is
// removed there.
func (s *Session) setFetchHeaders(req *http.Request) {
	h := req.Header
	site := fetchSite(req.URL)
	h["sec-fetch-site"] = []string{site}
	h["sec-fetch-mode"] = []string{"cors"}
	h["sec-fetch-dest"] = []string{"empty"}
	h["accept-language"] = []string{acceptLanguage}
	h["priority"] = []string{"u=1, i"}
	if site == "same-origin" && (req.Method == http.MethodGet || req.Method == http.MethodHead) {
		delete(h, "origin")
	}
	s.setClientHints(h)
	h[http.HeaderOrderKey] = fetchOrder
}

// navigationHeaders builds the headers of a Chrome page load typed into the
// address bar. A non-empty cookie adds the Cookie header.
func (s *Session) navigationHeaders(cookie string) http.Header {
	h := http.Header{
		"upgrade-insecure-requests": {"1"},
		"user-agent":                {s.userAgent},
		"accept":                    {navigationAccept},
		"sec-fetch-site":            {"none"},
		"sec-fetch-mode":            {"navigate"},
		"sec-fetch-user":            {"?1"},
		"sec-fetch-dest":            {"document"},
		"accept-language":           {acceptLanguage},
		"priority":                  {"u=0, i"},
		http.HeaderOrderKey:         navigationOrder,
	}
	if cookie != "" {
		h["cookie"] = []string{cookie}
	}
	s.setClientHints(h)
	return h
}
