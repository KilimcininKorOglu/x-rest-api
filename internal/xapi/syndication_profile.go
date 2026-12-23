package xapi

// The syndication profile page is the HTML page x.com renders for an embedded
// profile timeline. It needs no credential. Its tweets sit as JSON in the
// page's __NEXT_DATA__ script, in the GraphQL legacy shape.
//
// The page is not the account's latest tweets. Measured: the newest own tweets
// of two accounts were all missing from it, its newest tweet was weeks to more
// than a year old, and its order is not by date. It has one page and no cursor.
// x.com cuts a long post to about 280 characters with no mark.

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	http "github.com/bogdanfinn/fhttp"
)

const synProfileURL = "https://syndication.twitter.com/srv/timeline-profile/screen-name/"

// synNextDataRe finds the JSON the page carries for its client.
var synNextDataRe = regexp.MustCompile(`(?s)<script id="__NEXT_DATA__" type="application/json">(.*?)</script>`)

// synProfilePage is the subset of the page JSON this API reads. headerProps
// is absent when x.com has no profile page for the handle.
type synProfilePage struct {
	Props struct {
		PageProps struct {
			HeaderProps *struct {
				ScreenName string `json:"screenName"`
			} `json:"headerProps"`
			Timeline struct {
				Entries []struct {
					Type    string `json:"type"`
					Content struct {
						Tweet map[string]any `json:"tweet"`
					} `json:"content"`
				} `json:"entries"`
			} `json:"timeline"`
		} `json:"pageProps"`
	} `json:"props"`
}

// synWindow is the rate-limit window of the page (x-rate-limit-limit 30 per 15
// minutes, measured). It is the wait when a refusal names no reset time.
const synWindow = 15 * time.Minute

// SyndicationProfile reads the tweets of the syndication profile page of handle.
// It needs no credential. A handle that is not 1 to 15 letters, digits or
// underscores is ErrBadInput and sends no request. A handle the page has no
// profile for is ErrUserNotFound. A refusal is an UpstreamError with x.com's
// status and the wait in RetryAfter.
//
// After x.com refuses with 429, or answers with no request left in its window,
// no request is sent until x.com's reset time; each call in that time is a 429
// UpstreamError. Measured: every refused request got a reset about 15 minutes
// after itself, so requests sent while refused may keep the refusal going.
func (s *Session) SyndicationProfile(handle string) ([]Tweet, error) {
	if !handlePattern.MatchString(handle) {
		return nil, fmt.Errorf("syndication profile: %q is not an x.com handle: %w", handle, ErrBadInput)
	}
	if wait := s.synWait(); wait > 0 {
		return nil, &UpstreamError{Op: "SyndicationProfile", Status: http.StatusTooManyRequests, RetryAfter: wait, Unsent: true,
			Body: "x.com refused this page; no request is sent before its rate-limit reset"}
	}
	r, err := s.getPublic(s.syn, "syndication profile", synProfileURL+handle, "text/html")
	if err != nil {
		return nil, err
	}
	s.synObserve(r)
	if r.status < 200 || r.status >= 300 {
		up := &UpstreamError{Op: "SyndicationProfile", Status: r.status, Body: strings.TrimSpace(string(r.body))}
		if r.status == http.StatusTooManyRequests {
			up.RetryAfter = s.synWait()
		}
		return nil, up
	}
	return parseSynProfile(handle, r.body)
}

// synWait is how long no syndication profile request may be sent.
func (s *Session) synWait() time.Duration {
	s.synMu.Lock()
	defer s.synMu.Unlock()
	return time.Until(s.synUntil)
}

// synObserve records x.com's reset time after a 429 or after a reply that
// leaves no request in the window.
func (s *Session) synObserve(r publicReply) {
	if r.status != http.StatusTooManyRequests && r.header.Get("x-rate-limit-remaining") != "0" {
		return
	}
	until := synReset(r.header.Get("x-rate-limit-reset"))
	s.synMu.Lock()
	defer s.synMu.Unlock()
	s.synUntil = until
}

// synReset reads x-rate-limit-reset, a Unix time in seconds. A missing,
// unreadable or past value gives one window from now.
func synReset(v string) time.Time {
	now := time.Now()
	sec, err := strconv.ParseInt(v, 10, 64)
	if err != nil || !time.Unix(sec, 0).After(now) {
		return now.Add(synWindow)
	}
	return time.Unix(sec, 0)
}

// parseSynProfile reads the tweets out of a syndication profile page.
func parseSynProfile(handle string, body []byte) ([]Tweet, error) {
	m := synNextDataRe.FindSubmatch(body)
	if m == nil {
		return nil, fmt.Errorf("syndication profile %s: the page has no __NEXT_DATA__ script", handle)
	}
	var page synProfilePage
	if err := json.Unmarshal(m[1], &page); err != nil {
		return nil, fmt.Errorf("syndication profile %s: %w", handle, err)
	}
	pp := page.Props.PageProps
	if pp.HeaderProps == nil {
		return nil, fmt.Errorf("syndication profile %s: x.com serves no profile page for this handle: %w", handle, ErrUserNotFound)
	}
	var out []Tweet
	for _, e := range pp.Timeline.Entries {
		if e.Type != "tweet" {
			continue
		}
		if tw := parseTweet(synNode(e.Content.Tweet, true)); tw != nil {
			clearViewerFlags(tw)
			out = append(out, *tw)
		}
	}
	return out, nil
}

// synNode wraps a page tweet, which has the GraphQL legacy shape, in a GraphQL
// tweet node so parseTweet reads it. The card and the quoted tweet move to the
// places GraphQL keeps them; withQuote stops after one level of quotes.
func synNode(t map[string]any, withQuote bool) map[string]any {
	if t == nil {
		return nil
	}
	user := asMap(t["user"])
	node := map[string]any{
		"rest_id": t["id_str"],
		"legacy":  t,
		"core": map[string]any{"user_results": map[string]any{"result": map[string]any{
			"rest_id": user["id_str"],
			"legacy":  user,
		}}},
	}
	if card := asMap(t["card"]); card != nil {
		node["card"] = map[string]any{"legacy": card}
	}
	if q := asMap(t["quoted_status"]); q != nil && withQuote {
		node["quoted_status_result"] = map[string]any{"result": synNode(q, false)}
	}
	return node
}
