package xapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	http "github.com/bogdanfinn/fhttp"
)

// UpstreamError is returned when x.com replies with a non-2xx status, or with a
// 2xx GraphQL reply that holds only a transient error (Code -1) or refuses the
// account (Refused). It carries
// the HTTP status so the layer can mirror rate limits, plus the first x.com error
// Code/Msg and an HTML flag so the pool can tell a ban from a rate limit from a
// Cloudflare block.
type UpstreamError struct {
	Op     string
	Status int
	Body   string
	Code   int    // first x.com error code (0 when none), e.g. 32, 88, 326, 336, -1
	Msg    string // first x.com error message
	HTML   bool   // body was HTML (Cloudflare/anti-bot block, not a GraphQL error)
	// Refused marks a 2xx reply in which x.com refused this account for the op
	// (a refused search), so the pool cools the account like a rate limit.
	Refused bool
	// Unsent marks a refusal given without a request, because x.com's earlier
	// refusal still holds.
	Unsent bool
	// RetryAfter is how long the caller waits before this request can succeed;
	// 0 when it is unknown.
	RetryAfter time.Duration
}

func (e *UpstreamError) Error() string {
	return fmt.Sprintf("%s: upstream status %d: %s", e.Op, e.Status, e.Body)
}

// statusError is the UpstreamError for a reply with a non-2xx status.
func statusError(op string, resp *http.Response, body []byte) *UpstreamError {
	code, msg := parseXErrors(body)
	return &UpstreamError{
		Op: op, Status: resp.StatusCode, Body: truncate(body, 300),
		Code: code, Msg: msg, HTML: isHTMLBlock(resp.Header, body),
		RetryAfter: retryAfter(resp.StatusCode, resp.Header),
	}
}

// maxRetryAfter is the longest wait passed on, in seconds. x.com's windows are
// 15 minutes to a day, so a longer value is a broken header.
const maxRetryAfter = 24 * 60 * 60

// retryAfter is how long x.com asks to wait after a 429: Retry-After when it
// gives seconds, else the time to x-rate-limit-reset. It is 0 for any other
// status and when neither header names a future time.
func retryAfter(status int, h http.Header) time.Duration {
	if status != http.StatusTooManyRequests {
		return 0
	}
	if wait := secondsPast(h.Get("Retry-After"), 0); wait > 0 {
		return wait
	}
	return secondsPast(h.Get("x-rate-limit-reset"), time.Now().Unix())
}

// secondsPast is how far v, a whole number of seconds, lies past base: 0 when it
// is not a number or not past base, and maxRetryAfter at most.
func secondsPast(v string, base int64) time.Duration {
	sec, err := strconv.ParseInt(v, 10, 64)
	if err != nil || sec <= base {
		return 0
	}
	return time.Duration(min(sec-base, maxRetryAfter)) * time.Second
}

// QueryNotFound reports x.com's answer to a GraphQL request whose queryId it does
// not know: 404 with the body {"message":"Query not found"}. A stale
// transaction-id key also gets 404, but with an empty body.
func (e *UpstreamError) QueryNotFound() bool {
	if e.Status != http.StatusNotFound {
		return false
	}
	var b struct {
		Message string `json:"message"`
	}
	return json.Unmarshal([]byte(e.Body), &b) == nil && b.Message == "Query not found"
}

// TxRequiredError is returned when a hardened op (search) is called without the
// x-client-transaction-id. It is a caller configuration issue, not an upstream
// failure, so the HTTP layer maps it to 400.
type TxRequiredError struct {
	Op string
}

func (e *TxRequiredError) Error() string {
	return fmt.Sprintf("%s needs a valid x-client-transaction-id — set X_TX_ID "+
		"(copy it from a real search request's headers in DevTools); it is reusable "+
		"for a while, refresh it when search starts 404-ing", e.Op)
}

// parseXErrors extracts the first {code,message} from an x.com GraphQL error body.
func parseXErrors(body []byte) (int, string) {
	var r struct {
		Errors []struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(body, &r) == nil && len(r.Errors) > 0 {
		return r.Errors[0].Code, r.Errors[0].Message
	}
	return 0, ""
}

// replyError returns the failure x.com reported inside a 2xx GraphQL reply, or
// nil when the reply is a result (full, partial or empty). A transient error gets
// Code -1, the class the pool retries on another account; a refused search gets
// Refused, which cools the account for the op; a search page that still holds a
// timeline is a result; any other errors with no data are dataLessReplyError's.
func replyError(op string, status int, body []byte, payload map[string]any) error {
	if msg, busy := transientReplyError(payload); busy {
		return &UpstreamError{Op: op, Status: status, Body: truncate(body, 300), Code: -1, Msg: msg}
	}
	if msg, invalid := searchInvalid(payload); invalid {
		return fmt.Errorf("%w: x.com rejected the search query: %s", ErrBadInput, msg)
	}
	if msg, refused := searchRefused(payload); refused {
		return &UpstreamError{Op: op, Status: status, Body: truncate(body, 300), Msg: msg, Refused: true}
	}
	if searchPageFilled(payload) {
		return nil
	}
	return dataLessReplyError(op, payload)
}

// searchInvalid reports a search x.com rejected as the caller's mistake: a 2xx
// reply with no data and a Validation error pointing into search_by_raw_query, as
// in {"data":{"search_by_raw_query":{"communities_posts_search_page":{}}},
// "errors":[{"code":214,"kind":"Validation","message":"BadRequest:
// SearchQueryParsingException(ERROR_EMPTY_QUERY)","path":["search_by_raw_query",
// ...]}]}. x.com sends it for a query with no search term (blank, "OR" or "-" on
// the Community post search), whatever the account, so it must not cool the
// account as a refusal does. It returns the error message.
func searchInvalid(payload map[string]any) (string, bool) {
	if HasData(payload["data"]) {
		return "", false
	}
	for _, e := range asSlice(payload["errors"]) {
		m := asMap(e)
		path := asSlice(m["path"])
		if len(path) > 0 && asString(path[0]) == "search_by_raw_query" && asString(m["kind"]) == "Validation" {
			return asString(m["message"]), true
		}
	}
	return "", false
}

// searchRefused reports x.com's refusal of an account's search: a 2xx reply whose
// search page is empty and whose error points into search_by_raw_query, as in
// {"data":{"search_by_raw_query":{"search_timeline":{}}},"errors":[{"message":
// "Internal server error","path":["search_by_raw_query","search_timeline",
// "timeline"]}]}. x.com sends it to that account for every query, so it is a
// refusal of the account, not an empty result. It returns the error message.
func searchRefused(payload map[string]any) (string, bool) {
	if searchPageFilled(payload) {
		return "", false
	}
	for _, e := range asSlice(payload["errors"]) {
		m := asMap(e)
		if path := asSlice(m["path"]); len(path) > 0 && asString(path[0]) == "search_by_raw_query" {
			return asString(m["message"]), true
		}
	}
	return "", false
}

// searchPageFilled reports whether any page under search_by_raw_query carries a
// field. The page name depends on the op: search_timeline for SearchTimeline,
// communities_posts_search_page for the Community post search.
func searchPageFilled(payload map[string]any) bool {
	for _, page := range asMap(dig(payload, "data", "search_by_raw_query")) {
		if len(asMap(page)) > 0 {
			return true
		}
	}
	return false
}

// transientErrors are the x.com service-level error names that mean the backend
// was busy or timed out, not that the account or the request is at fault.
var transientErrors = map[string]bool{"DeadlineExceeded": true, "LoadShed": true, "Dependency": true}

// transientReplyError reports a 2xx GraphQL reply that carries no data and a
// transient service error, and returns that error's message. x.com answers a
// timed-out read as {"data":{"user":{}},"errors":[{"name":"DeadlineExceeded",
// "message":"DeadlineExceeded: Unspecified"}]}; without this check the empty data
// reads as "not found". The empty field may sit deeper: a list timeline read
// with a cursor x.com cannot use comes back as {"data":{"list":{
// "tweets_timeline":{}}},"errors":[{"name":"DependencyError",...}]}, so the
// data check looks through nested objects. A reply that still carries data is a
// partial result and is returned as is. The name may be missing or generic
// ("GenericError"), so a match on either the name or the message prefix counts.
func transientReplyError(payload map[string]any) (string, bool) {
	if HasData(payload["data"]) {
		return "", false
	}
	for _, e := range asSlice(payload["errors"]) {
		m := asMap(e)
		msg := asString(m["message"])
		prefix, _, _ := strings.Cut(msg, ":")
		if transientErrors[asString(m["name"])] || transientErrors[prefix] {
			return msg, true
		}
	}
	return "", false
}

// isHTMLBlock reports whether a response body is an HTML anti-bot page rather
// than a GraphQL JSON error. x.com sits behind Cloudflare, so a cf-ray header is
// present on every response and is NOT by itself a block; only an actual HTML
// body counts. A GraphQL error body is JSON and starts with '{'.
func isHTMLBlock(h http.Header, body []byte) bool {
	if strings.Contains(strings.ToLower(h.Get("content-type")), "text/html") {
		return true
	}
	return bytes.HasPrefix(bytes.TrimSpace(body), []byte("<"))
}

// reservedPaths are x.com URL segments that are not usernames, so a profile URL
// that starts with one is not a handle.
var reservedPaths = map[string]bool{
	"i": true, "home": true, "search": true, "explore": true, "notifications": true,
	"messages": true, "settings": true, "compose": true, "hashtag": true, "intent": true,
}

// normalizeHandle accepts a bare handle, @handle, a numeric id, or a profile URL
// (x.com/handle, x.com/i/user/<id>, twitter.com/handle) and returns the handle or
// numeric id. A URL to /i/user/<id> yields the numeric id, which resolveUID then
// treats as an id rather than a handle.
func normalizeHandle(h string) string {
	h = strings.TrimSpace(h)
	// A real handle is only [A-Za-z0-9_]; a '/' or '.' means a URL or domain, so
	// resolve it as one and never fall back to the raw string (an invalid URL is
	// not a handle).
	if strings.ContainsAny(h, "/.") {
		return userRefFromURL(h)
	}
	return strings.TrimPrefix(h, "@")
}

// userRefFromURL extracts a handle or numeric id from an x.com/twitter.com profile
// URL, or "" when the string is not such a URL. A missing scheme is tolerated.
func userRefFromURL(s string) string {
	u, ok := parseProfileURL(s)
	if !ok {
		return ""
	}
	return userRefFromPath(u.Path)
}

// parseProfileURL parses s as a profile URL, tolerating a missing scheme, and
// reports whether its host is one this API resolves handles from.
func parseProfileURL(s string) (*url.URL, bool) {
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil, false
	}
	host := strings.ToLower(strings.TrimPrefix(u.Hostname(), "www."))
	if host != "x.com" && host != "twitter.com" && host != "mobile.twitter.com" {
		return nil, false
	}
	return u, true
}

// userRefFromPath resolves a profile path to a handle or a numeric id, or "" when
// the path names something other than a profile.
func userRefFromPath(path string) string {
	var segs []string
	for seg := range strings.SplitSeq(strings.Trim(path, "/"), "/") {
		if seg != "" {
			segs = append(segs, seg)
		}
	}
	if len(segs) == 0 {
		return ""
	}
	// /i/user/<id> -> the numeric id.
	if segs[0] == "i" {
		if len(segs) >= 3 && segs[1] == "user" && isDigits(segs[2]) {
			return segs[2]
		}
		return ""
	}
	if reservedPaths[strings.ToLower(segs[0])] {
		return ""
	}
	return segs[0]
}

// isDigits reports whether s is a non-empty run of ASCII digits (a numeric id).
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// truncate returns at most n bytes of b as a string.
func truncate(b []byte, n int) string {
	if len(b) > n {
		return string(b[:n])
	}
	return string(b)
}
