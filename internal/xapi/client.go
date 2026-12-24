package xapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"strconv"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"

	"x-rest-api/internal/logging"
)

// parseRateLimit extracts the x-rate-limit-* headers. It returns nil unless
// remaining and reset are both present and valid, because the pool locks an
// account when remaining reads 0: an absent or unreadable value must not count
// as an exhausted budget. A present value that is not a non-negative number is
// logged. An unreadable limit only leaves Limit at 0; nothing decides on it.
func parseRateLimit(ctx context.Context, h http.Header) *RateLimit {
	rem, reset := h.Get("x-rate-limit-remaining"), h.Get("x-rate-limit-reset")
	if rem == "" || reset == "" {
		return nil
	}
	remaining, err := strconv.Atoi(rem)
	if err != nil || remaining < 0 {
		logging.Warnf(ctx, "xapi: ignoring rate-limit headers: x-rate-limit-remaining %.20q", rem)
		return nil
	}
	resetAt, err := strconv.ParseInt(reset, 10, 64)
	if err != nil || resetAt < 0 {
		logging.Warnf(ctx, "xapi: ignoring rate-limit headers: x-rate-limit-reset %.20q", reset)
		return nil
	}
	rl := &RateLimit{Remaining: remaining, Reset: resetAt}
	if limit := h.Get("x-rate-limit-limit"); limit != "" {
		n, err := strconv.Atoi(limit)
		if err != nil || n < 0 {
			logging.Warnf(ctx, "xapi: unreadable x-rate-limit-limit %.20q", limit)
			return rl
		}
		rl.Limit = n
	}
	return rl
}

const (
	baseURL  = "https://x.com/i/api/graphql"
	pageSize = 100 // x.com caps most timelines around 100/page
)

// txRequired lists ops x.com refuses (404) without a valid x-client-transaction-id.
// Most ops ignore it; search is the hardened one. Keep this tight, because a
// needless tx header only adds a failure mode.
var txRequired = map[string]bool{"SearchTimeline": true}

// XClient is a client over x.com's private GraphQL API, bound to one account and
// the shared transport. Build a fresh one per request with NewClientFor.
type XClient struct {
	sess       *Session
	acct       Account
	rateLimits map[string]*RateLimit // of the last reply of each op that named them
	http       tls_client.HttpClient // the account's own transport
	httpErr    error                 // why the account's transport could not be built
	ctx        context.Context       // ends the requests of the client
}

// RateLimit holds the x-rate-limit-* headers of one upstream response.
type RateLimit struct {
	Limit     int
	Remaining int
	Reset     int64 // unix seconds
}

// NewClientFor binds the shared session to an account and its own transport. A
// transport that cannot be built fails every call of the client.
func NewClientFor(sess *Session, acct Account) *XClient {
	cl, err := sess.accountClient(acct)
	return &XClient{sess: sess, acct: acct, rateLimits: map[string]*RateLimit{}, http: cl, httpErr: err, ctx: context.Background()}
}

// WithContext makes the account requests of c end with ctx, and returns c. Bind
// a read to its caller this way, never a write: x.com may have carried out a
// write that was cut, and a caller that repeats it carries it out twice.
func (c *XClient) WithContext(ctx context.Context) *XClient {
	c.ctx = ctx
	return c
}

// TransportError is a request that got no answer from x.com: the proxy or
// network could not be reached, the request timed out, or the account's
// transport could not be built. The message is the cause's.
type TransportError struct{ Err error }

func (e *TransportError) Error() string { return e.Err.Error() }

func (e *TransportError) Unwrap() error { return e.Err }

// do sends an account request through the account's own transport, with the
// headers Chrome adds to a fetch() of the x.com page. A request that gets no
// reply fails with a TransportError.
func (c *XClient) do(req *http.Request) (*http.Response, error) {
	if c.httpErr != nil {
		return nil, &TransportError{Err: c.httpErr}
	}
	c.sess.setFetchHeaders(req)
	resp, err := c.http.Do(req.WithContext(c.ctx))
	if err != nil {
		return nil, &TransportError{Err: err}
	}
	return resp, nil
}

// RateLimits returns the last rate-limit info x.com sent for each op this client
// called. One method can call several ops, and x.com limits each by itself.
func (c *XClient) RateLimits() map[string]*RateLimit { return c.rateLimits }

// noteRateLimit keeps the rate-limit headers of a reply for the op that got it.
func (c *XClient) noteRateLimit(op string, h http.Header) {
	if rl := parseRateLimit(c.ctx, h); rl != nil {
		c.rateLimits[op] = rl
	}
}

// TweetThread is the focal tweet of a TweetDetail plus its reply thread.
type TweetThread struct {
	Tweet   *Tweet  `json:"tweet"`
	Replies []Tweet `json:"replies"`
}

// call fills an op template with the dynamic variables and replays the request.
// When x.com refuses the transaction-id with 404 the key is rebuilt, and a read
// is sent once more with an id from the new key.
func (c *XClient) call(op string, variables map[string]any) (map[string]any, error) {
	r, err := opSpecFor(c.sess, op, variables)
	if err != nil {
		return nil, err
	}
	send := func() (map[string]any, int, error) { return c.send(r, op) }
	return sendWithKeyRetry(send, c.sess.rebuildTransactionKey, isReadOp(r.op, op))
}

// send builds and sends one GraphQL request. It returns the gen of the key that
// made its transaction-id (0 when it carried none or a pinned one).
func (c *XClient) send(r resolvedOp, op string) (map[string]any, int, error) {
	req, err := buildGraphQLRequest(r.op, op, r.vars)
	if err != nil {
		return nil, 0, err
	}
	txValue, gen, err := c.transactionIDFor(r.op, op)
	if err != nil {
		return nil, 0, err
	}
	req.Header = c.sess.headers(c.acct, "en", txValue)

	resp, err := c.do(req)
	if err != nil {
		return nil, gen, fmt.Errorf("%s: %w", op, err)
	}
	c.noteRateLimit(op, resp.Header)
	payload, _, err := decodeGraphQL(resp, op)
	return payload, gen, err
}

// postReads lists the GraphQL reads that x.com serves over POST; every other
// POST op is a write.
var postReads = map[string]bool{"HomeTimeline": true, "HomeLatestTimeline": true}

// isReadOp reports whether an op only reads, so sending it twice is harmless.
func isReadOp(s OpSpec, op string) bool {
	return s.Method != http.MethodPost || postReads[op]
}

// sendWithKeyRetry sends a request. When x.com answers 404 to a transaction-id
// made by a built key, it asks rebuild for a newer key; a read is then sent once
// more. A write is not repeated, because a 404 is not proof that x.com did not
// carry it out.
func sendWithKeyRetry[T any](send func() (T, int, error), rebuild func(gen int) bool, read bool) (T, error) {
	reply, gen, err := send()
	if gen == 0 || !isNotFound(err) || !rebuild(gen) || !read {
		return reply, err
	}
	reply, _, err = send()
	return reply, err
}

// isNotFound reports whether x.com answered the request with a 404 that can come
// from a stale key. An unknown queryId also gets 404, but a new key cannot fix
// it, so it is left out.
func isNotFound(err error) bool {
	var up *UpstreamError
	return errors.As(err, &up) && up.Status == http.StatusNotFound && !up.QueryNotFound()
}

// transactionIDFor returns the x-client-transaction-id for an op and the gen of
// the key that made it. x.com attaches one to every request. Some ops (search,
// bookmark mutations) hard-reject its absence with 404, while others tolerate a
// missing one, so a generation failure only aborts the ops listed in txRequired.
func (c *XClient) transactionIDFor(s OpSpec, op string) (string, int, error) {
	path := fmt.Sprintf("/i/api/graphql/%s/%s", s.QueryID, op)
	txValue, gen, txErr := c.sess.transactionID(s.Method, path)
	if (txErr != nil || txValue == "") && txRequired[op] {
		if txErr != nil {
			return "", 0, fmt.Errorf("%s: %w", op, txErr)
		}
		return "", 0, &TxRequiredError{Op: op}
	}
	return txValue, gen, nil
}

// readBody reads a response body to the end and closes it. A failed close is
// returned with any read error, so no transport error is dropped.
func readBody(body io.ReadCloser) ([]byte, error) {
	data, readErr := io.ReadAll(body)
	closeErr := body.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return nil, err
	}
	return data, nil
}

// decodeGraphQL closes the response, maps a non-2xx onto UpstreamError and
// decodes the body. It also reports the HTTP status, which the guest path needs
// to decide whether re-minting its token is worth a retry.
func decodeGraphQL(resp *http.Response, op string) (map[string]any, int, error) {
	body, err := readBody(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("%s: read body: %w", op, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, resp.StatusCode, statusError(op, resp, body)
	}
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, resp.StatusCode, fmt.Errorf("%s: decode json: %w", op, err)
	}
	if err := replyError(op, resp.StatusCode, body, out); err != nil {
		return nil, resp.StatusCode, err
	}
	return out, resp.StatusCode, nil
}

// callForm sends a form-urlencoded POST to a legacy REST 1.1/2.0 endpoint (not
// GraphQL), reusing the session's auth headers but overriding content-type. op is
// a label used only for error/rate-limit bookkeeping.
func (c *XClient) callForm(op, apiURL string, form url.Values) (map[string]any, error) {
	req, err := http.NewRequest(http.MethodPost, apiURL, bytes.NewReader([]byte(form.Encode())))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	req.Header = c.sess.headers(c.acct, "en", "")
	// Override in place with the lowercase key headers() uses; Header.Set would add
	// a second canonical "Content-Type" that x.com may read instead.
	req.Header["content-type"] = []string{"application/x-www-form-urlencoded"}
	return c.doForm(op, req)
}

// callFormGet sends a GET to a legacy REST 1.1 endpoint with query params (DM
// reads), reusing the session auth headers. It is the GET counterpart of callForm.
func (c *XClient) callFormGet(op, apiURL string, params url.Values) (map[string]any, error) {
	req, err := c.restGet(op, apiURL, params)
	if err != nil {
		return nil, err
	}
	return c.doForm(op, req)
}

// callGetJSON sends a GET to a REST 1.1 endpoint and decodes the JSON reply
// into out. It serves replies that are not a JSON object, such as the arrays
// the trends endpoints answer with.
func (c *XClient) callGetJSON(op, apiURL string, params url.Values, out any) error {
	req, err := c.restGet(op, apiURL, params)
	if err != nil {
		return err
	}
	body, err := c.doRaw(op, req)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("%s: decode json: %w", op, err)
	}
	return nil
}

// restGet builds a REST 1.1 GET with the query params and the session auth
// headers.
func (c *XClient) restGet(op, apiURL string, params url.Values) (*http.Request, error) {
	u := apiURL
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	req.Header = c.sess.headers(c.acct, "en", "")
	return req, nil
}

// doRaw sends a prepared REST request and returns the raw response body, sharing
// rate-limit and upstream-error handling across the form-POST, query-GET, and
// json-POST paths. Callers decode the body themselves.
func (c *XClient) doRaw(op string, req *http.Request) ([]byte, error) {
	resp, err := c.do(req)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", op, err)
	}
	c.noteRateLimit(op, resp.Header)
	body, err := readBody(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s: read body: %w", op, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, statusError(op, resp, body)
	}
	return body, nil
}

// doForm sends a prepared REST request and decodes the JSON response. An empty
// body decodes to a nil map (some deletes return no content).
func (c *XClient) doForm(op string, req *http.Request) (map[string]any, error) {
	body, err := c.doRaw(op, req)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if len(body) > 0 {
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, fmt.Errorf("%s: decode json: %w", op, err)
		}
	}
	return out, nil
}

// callJSONRaw POSTs a JSON payload to a REST endpoint and returns the raw body,
// reusing the session auth headers with the given content-type. Used by endpoints
// whose payload is a JSON object (DM send) or whose reply is newline-delimited
// JSON chunks (Grok). A non-empty txPath makes it attach x-client-transaction-id
// derived from that path, which the grok.x.com API rejects a request without.
// A 404 to its transaction-id gets a new key for the next call; the POST itself
// is not repeated.
func (c *XClient) callJSONRaw(op, apiURL, txPath, contentType string, payload any) ([]byte, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%s: marshal payload: %w", op, err)
	}
	send := func() ([]byte, int, error) { return c.postJSON(op, apiURL, txPath, contentType, b) }
	return sendWithKeyRetry(send, c.sess.rebuildTransactionKey, false)
}

// postJSON sends one JSON POST for callJSONRaw and returns the gen of the key
// that made its transaction-id (0 when it carried none).
func (c *XClient) postJSON(op, apiURL, txPath, contentType string, b []byte) ([]byte, int, error) {
	req, err := http.NewRequest(http.MethodPost, apiURL, bytes.NewReader(b))
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", op, err)
	}
	tx, gen := "", 0
	if txPath != "" {
		if tx, gen, err = c.sess.transactionID(http.MethodPost, txPath); err != nil {
			return nil, 0, fmt.Errorf("%s: %w", op, err)
		}
	}
	req.Header = c.sess.headers(c.acct, "en", tx)
	req.Header["content-type"] = []string{contentType}
	body, err := c.doRaw(op, req)
	return body, gen, err
}

// callJSON is callJSONRaw (application/json, no transaction-id) with a single
// JSON-object reply decoded to a map.
func (c *XClient) callJSON(op, apiURL string, payload any) (map[string]any, error) {
	body, err := c.callJSONRaw(op, apiURL, "", "application/json", payload)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if len(body) > 0 {
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, fmt.Errorf("%s: decode json: %w", op, err)
		}
	}
	return out, nil
}

// buildRequest constructs the GET (query string) or POST (json body) request for
// an op, encoding variables and features as compact JSON.
// buildGraphQLRequest builds the GraphQL request for an op spec. It needs no
// account, so both the session-backed path and the guest path share it.
func buildGraphQLRequest(s OpSpec, op string, v map[string]any) (*http.Request, error) {
	varsJSON, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("%s: marshal variables: %w", op, err)
	}
	featsJSON, err := json.Marshal(s.Features)
	if err != nil {
		return nil, fmt.Errorf("%s: marshal features: %w", op, err)
	}

	if s.Method == "POST" {
		payload, err := json.Marshal(map[string]any{
			"variables": v, "features": s.Features, "queryId": s.QueryID,
		})
		if err != nil {
			return nil, fmt.Errorf("%s: marshal body: %w", op, err)
		}
		u := fmt.Sprintf("%s/%s/%s", baseURL, s.QueryID, op)
		return http.NewRequest(http.MethodPost, u, bytes.NewReader(payload))
	}

	qs := "variables=" + url.QueryEscape(string(varsJSON)) +
		"&features=" + url.QueryEscape(string(featsJSON))
	u := fmt.Sprintf("%s/%s/%s?%s", baseURL, s.QueryID, op, qs)
	return http.NewRequest(http.MethodGet, u, nil)
}

// paginate follows the bottom cursor until it has count records (or runs dry),
// then dedups by rest_id preserving order (cursors overlap by one). It starts
// from startCursor and returns the trailing cursor; with a start cursor it reads
// one page with records, so callers can step pagination manually. Every page
// asks x.com for pageSize records whatever count is: x.com keeps a slot on a
// page for each record the account cannot see, so small pages come back empty
// mid-list (ListOwnerships at size 1 gave 1, 1, 0, 0, 1, 1), and two empty pages
// end the paging. Every record of the pages read is returned, so the result
// can hold more than count.
func paginate[T any](
	c *XClient, op string, variables map[string]any,
	parse func(map[string]any) ([]T, string), key func(T) string, count int, startCursor string,
) ([]T, string, error) {
	return pageThrough(pageFetch(c, op, variables), parse, key, count, startCursor, endRule(op))
}

// pageFetch returns the page fetch of paginate: op with variables, a page of
// pageSize records and the cursor when one is given.
func pageFetch(c *XClient, op string, variables map[string]any) func(cur string) (map[string]any, error) {
	return func(cur string) (map[string]any, error) {
		v := map[string]any{"count": pageSize}
		maps.Copy(v, variables)
		if cur != "" {
			v["cursor"] = cur
		}
		return c.call(op, v)
	}
}

// endRule returns the op's own end-of-results test, or nil when it has none.
func endRule(op string) func(sent, next string) bool {
	if op == "SearchTimeline" {
		return searchEnded
	}
	return nil
}

// searchEnded reports that a search ran out of results. Past the last result
// x.com keeps answering with a page and a new cursor that differs from the sent
// one only after its first 64 characters (a page counter); a cursor for more
// results differs within them, because it carries the oldest tweet's id.
func searchEnded(sent, next string) bool {
	p := min(64, len(sent), len(next))
	return p > 0 && sent[:p] == next[:p]
}

// pageThrough is the paging loop of paginate over a page fetcher. It stops at
// count records, when no cursor comes, and at the end of the data, where it
// returns the cursor as "": pageEnd names the ends a page shows, and two empty
// pages in a row end the data too, because x.com keeps sending a fresh cursor
// on every empty page past the end and a caller following it would never stop.
// A call with a start cursor reads one page with records, or reads on past an
// empty page to reach the second one. It returns every record of the pages
// read, never cut to count: the cursor points past the last page, so a cut
// would hide the rest of that page from a caller that follows it (x.com sent
// about 20 tweets and 70 followers for a page of 7).
func pageThrough[T any](
	fetch func(cursor string) (map[string]any, error),
	parse func(map[string]any) ([]T, string), key func(T) string, count int, startCursor string,
	ended func(sent, next string) bool,
) ([]T, string, error) {
	var out []T
	cur := startCursor
	single := startCursor != ""
	sent := map[string]bool{}
	empty := 0
	for len(out) < count && empty < 2 {
		last := cur
		sent[cur] = true
		payload, err := fetch(cur)
		if err != nil {
			return nil, "", err
		}
		recs, next := parse(payload)
		recs, cur = pageEnd(recs, last, next, sent, ended)
		if len(recs) == 0 {
			empty++
		} else {
			empty = 0
			out = append(out, recs...)
		}
		if cur == "" || (single && len(recs) > 0) {
			break
		}
	}
	if empty >= 2 {
		cur = ""
	}
	return dedup(out, key), cur, nil
}

// pageEnd returns a page's records and the cursor to follow, "" when the page
// ends the data: its cursor is one this call already sent, so the page repeats
// and the cursor would loop. A non-nil ended marks an op's end by the cursor
// sent and the one that came back; that page repeats the last one, so its
// records are dropped.
func pageEnd[T any](recs []T, sent, next string, seen map[string]bool, ended func(sent, next string) bool) ([]T, string) {
	if ended != nil && ended(sent, next) {
		return nil, ""
	}
	if seen[next] {
		return recs, ""
	}
	return recs, next
}

// dedup removes repeated records by key, preserving order.
func dedup[T any](in []T, key func(T) string) []T {
	seen := map[string]bool{}
	out := make([]T, 0, len(in))
	for _, x := range in {
		k := key(x)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, x)
	}
	return out
}

func tweetKey(t Tweet) string { return t.RestID }
func userKey(u XUser) string  { return u.RestID }

// ------------------------------- users ---------------------------------- //

// GetUser fetches a profile by @handle.
func (c *XClient) GetUser(handle string) (*XUser, error) {
	payload, err := c.call("UserByScreenName", map[string]any{"screen_name": normalizeHandle(handle)})
	if err != nil {
		return nil, err
	}
	return parseUserByScreenName(payload), nil
}

// resolveUID returns the numeric id for a handle or id, resolving handles through
// GetUser first.
func (c *XClient) resolveUID(handleOrID string) (string, error) {
	s := normalizeHandle(handleOrID)
	if isDigits(s) {
		return s, nil
	}
	u, err := c.GetUser(s)
	if err != nil {
		return "", err
	}
	if u == nil || u.RestID == "" {
		return "", fmt.Errorf("%w: %q", ErrUserNotFound, handleOrID)
	}
	return u.RestID, nil
}

// userGoneCodes are the codes x.com's REST 1.1 user actions answer for a user
// id with no account, measured live: 34 (404, most actions), 50 (404, block)
// and 108 (403, follow).
var userGoneCodes = map[int]bool{34: true, 50: true, 108: true}

// userAction posts user_id to the REST 1.1 user action at path (for example
// "friendships/create") for a user given by @handle or numeric id. An id x.com
// has no account for is ErrUserNotFound, because the raw 404 would make the
// pool cool the account down for a caller's mistake.
func (c *XClient) userAction(op, path, handleOrID string) error {
	uid, err := c.resolveUID(handleOrID)
	if err != nil {
		return err
	}
	_, err = c.callForm(op, "https://x.com/i/api/1.1/"+path+".json", url.Values{"user_id": {uid}})
	var up *UpstreamError
	if errors.As(err, &up) && userGoneCodes[up.Code] {
		return fmt.Errorf("%w: no account has id %s (x.com code %d)", ErrUserNotFound, uid, up.Code)
	}
	return err
}

// Follow follows a user by @handle or numeric id (REST 1.1 friendships/create).
func (c *XClient) Follow(handleOrID string) error {
	return c.userAction("FollowUser", "friendships/create", handleOrID)
}

// Unfollow unfollows a user by @handle or numeric id (REST 1.1 friendships/destroy).
func (c *XClient) Unfollow(handleOrID string) error {
	return c.userAction("UnfollowUser", "friendships/destroy", handleOrID)
}

// Mute mutes a user by @handle or numeric id (REST 1.1 mutes/users/create). A
// mute hides the target's posts from the account without unfollowing them.
func (c *XClient) Mute(handleOrID string) error {
	return c.userAction("MuteUser", "mutes/users/create", handleOrID)
}

// Unmute reverses Mute by @handle or numeric id (REST 1.1 mutes/users/destroy).
func (c *XClient) Unmute(handleOrID string) error {
	return c.userAction("UnmuteUser", "mutes/users/destroy", handleOrID)
}

// Block blocks a user by @handle or numeric id (REST 1.1 blocks/create). A block
// hides the target from the account and removes any mutual follow.
func (c *XClient) Block(handleOrID string) error {
	return c.userAction("BlockUser", "blocks/create", handleOrID)
}

// Unblock reverses Block by @handle or numeric id (REST 1.1 blocks/destroy).
func (c *XClient) Unblock(handleOrID string) error {
	return c.userAction("UnblockUser", "blocks/destroy", handleOrID)
}

// BlockedAccounts lists the authenticated account's blocked users
// (BlockedAccountsAll). It is account-scoped, so it takes no target id.
func (c *XClient) BlockedAccounts(count int, cursor string) ([]XUser, string, error) {
	return paginate(c, "BlockedAccountsAll", map[string]any{}, parseTimelineUsers, userKey, count, cursor)
}

// MutedAccounts lists the authenticated account's muted users (MutedAccounts).
// It is account-scoped, so it takes no target id.
func (c *XClient) MutedAccounts(count int, cursor string) ([]XUser, string, error) {
	return paginate(c, "MutedAccounts", map[string]any{}, parseTimelineUsers, userKey, count, cursor)
}

// Me returns the authenticated account's own profile (Viewer). It is
// account-scoped.
func (c *XClient) Me() (*XUser, error) {
	payload, err := c.call("Viewer", map[string]any{})
	if err != nil {
		return nil, err
	}
	u := parseUserResult(asMap(dig(payload, "data", "viewer", "user_results", "result")))
	if u == nil {
		return nil, replyErrorf("Me: %s", responseErr(payload))
	}
	return u, nil
}

// ---------------------------- tweet timelines --------------------------- //

func (c *XClient) userTimeline(op, handle string, count int, cursor string) ([]Tweet, string, error) {
	uid, err := c.resolveUID(handle)
	if err != nil {
		return nil, "", err
	}
	return paginate(c, op, map[string]any{"userId": uid}, parseTimelineTweets, tweetKey, count, cursor)
}

func (c *XClient) UserTweets(handle string, count int, cursor string) ([]Tweet, string, error) {
	return c.userTimeline("UserTweets", handle, count, cursor)
}

func (c *XClient) UserReplies(handle string, count int, cursor string) ([]Tweet, string, error) {
	return c.userTimeline("UserTweetsAndReplies", handle, count, cursor)
}

// UserRepliesOnly returns only a user's replies (the "with_replies" tab's
// replies-only variant), without their standalone posts.
func (c *XClient) UserRepliesOnly(handle string, count int, cursor string) ([]Tweet, string, error) {
	return c.userTimeline("UserRepliesTimeline", handle, count, cursor)
}

// UserReposts returns the tweets a user has reposted (their "reposts" tab).
func (c *XClient) UserReposts(handle string, count int, cursor string) ([]Tweet, string, error) {
	return c.userTimeline("UserRepostsTimeline", handle, count, cursor)
}

// UserOriginals returns a user's own posts without their reposts (the
// profile's "posts_only" view). popular asks x.com for the most-liked order.
func (c *XClient) UserOriginals(handle string, popular bool, count int, cursor string) ([]Tweet, string, error) {
	uid, err := c.resolveUID(handle)
	if err != nil {
		return nil, "", err
	}
	return paginate(c, "UserOriginalsTimeline", OriginalsVars(uid, popular), parseTimelineTweets, tweetKey, count, cursor)
}

// OriginalsVars builds the UserOriginalsTimeline variables for user uid. The
// x.com client sends sortByMostLiked only for the popular order, so the latest
// order leaves it out.
func OriginalsVars(uid string, popular bool) map[string]any {
	vars := map[string]any{"userId": uid}
	if popular {
		vars["sortByMostLiked"] = true
	}
	return vars
}

func (c *XClient) UserMedia(handle string, count int, cursor string) ([]Tweet, string, error) {
	return c.userTimeline("UserMedia", handle, count, cursor)
}

func (c *XClient) UserHighlights(handle string, count int, cursor string) ([]Tweet, string, error) {
	return c.userTimeline("UserHighlightsTweets", handle, count, cursor)
}

// UserArticleTweets returns the posts on a user's profile Articles tab: the
// tweets that carry the user's long-form Articles, each in Tweet.Article. It
// works for any user, unlike Articles, which reads only the signed-in account's.
func (c *XClient) UserArticleTweets(handle string, count int, cursor string) ([]Tweet, string, error) {
	return c.userTimeline("UserArticlesTweets", handle, count, cursor)
}

// Likes returns a user's liked tweets.
func (c *XClient) Likes(handle string, count int, cursor string) ([]Tweet, string, error) {
	return c.userTimeline("Likes", handle, count, cursor)
}

// HomeLatest returns the chronological ("Following") home timeline.
func (c *XClient) HomeLatest(count int, cursor string) ([]Tweet, string, error) {
	return paginate(c, "HomeLatestTimeline", map[string]any{}, parseTimelineTweets, tweetKey, count, cursor)
}

// GetUserByID fetches a profile by numeric id (UserByRestId).
func (c *XClient) GetUserByID(id string) (*XUser, error) {
	payload, err := c.call("UserByRestId", map[string]any{"userId": id})
	if err != nil {
		return nil, err
	}
	return parseUserByScreenName(payload), nil
}

// searchVars builds the SearchTimeline variables for a product.
func searchVars(query, product string) map[string]any {
	if product == "" {
		product = "Latest"
	}
	return map[string]any{"rawQuery": query, "querySource": "typed_query", "product": product}
}

// Search runs SearchTimeline for tweets. product: Latest | Top | Media | Lists.
func (c *XClient) Search(query, product string, count int, cursor string) ([]Tweet, string, error) {
	return paginate(c, "SearchTimeline", searchVars(query, product), parseTimelineTweets, tweetKey, count, cursor)
}

// SearchUsers runs SearchTimeline with product=People, returning users.
func (c *XClient) SearchUsers(query string, count int, cursor string) ([]XUser, string, error) {
	return paginate(c, "SearchTimeline", searchVars(query, "People"), parseTimelineUsers, userKey, count, cursor)
}

func (c *XClient) ListTweets(listID string, count int, cursor string) ([]Tweet, string, error) {
	return listPaginate(c, "ListLatestTweetsTimeline", "tweets_timeline", listID, parseTimelineTweets, tweetKey, count, cursor)
}

// ModeratedReplies returns the hidden replies under a root tweet, keyed by
// rootTweetId. It is the read companion of HideReply/UnhideReply.
func (c *XClient) ModeratedReplies(rootTweetID string, count int, cursor string) ([]Tweet, string, error) {
	return paginate(c, "ModeratedTimeline", map[string]any{"rootTweetId": rootTweetID},
		parseTimelineTweets, tweetKey, count, cursor)
}

func (c *XClient) CommunityTweets(communityID string, count int, cursor string) ([]Tweet, string, error) {
	return paginate(c, "CommunityTweetsTimeline", map[string]any{"communityId": communityID},
		parseTimelineTweets, tweetKey, count, cursor)
}

func (c *XClient) Bookmarks(count int, cursor string) ([]Tweet, string, error) {
	return paginate(c, "Bookmarks", map[string]any{}, parseTimelineTweets, tweetKey, count, cursor)
}

// BookmarkFolderTweets returns the tweets in one bookmark folder, keyed by
// bookmark_collection_id.
func (c *XClient) BookmarkFolderTweets(folderID string, count int, cursor string) ([]Tweet, string, error) {
	return paginate(c, "BookmarkFolderTimeline", map[string]any{"bookmark_collection_id": folderID},
		parseTimelineTweets, tweetKey, count, cursor)
}

// Home returns the ranked home feed.
func (c *XClient) Home(count int, cursor string) ([]Tweet, string, error) {
	return paginate(c, "HomeTimeline", map[string]any{}, parseTimelineTweets, tweetKey, count, cursor)
}

// -------------------- single tweet + engagement ------------------------- //

// GetTweet returns the focal tweet of a TweetDetail plus its reply thread.
// Tweet is nil when the page holds no tweet with that id (deleted or unknown).
func (c *XClient) GetTweet(tweetID string) (*TweetThread, error) {
	payload, err := c.call("TweetDetail", map[string]any{"focalTweetId": tweetID})
	if err != nil {
		return nil, err
	}
	tweets := parseDetailTweets(payload)
	thread := &TweetThread{Replies: []Tweet{}}
	for i := range tweets {
		if tweets[i].RestID == tweetID {
			t := tweets[i]
			thread.Tweet = &t
		} else {
			thread.Replies = append(thread.Replies, tweets[i])
		}
	}
	return thread, nil
}

// GetTweetResult returns a single tweet by id (TweetResultByRestId), without its
// reply thread.
func (c *XClient) GetTweetResult(tweetID string) (*Tweet, error) {
	payload, err := c.call("TweetResultByRestId", map[string]any{"tweetId": tweetID})
	if err != nil {
		return nil, err
	}
	return parseTweet(asMap(dig(payload, "data", "tweetResult", "result"))), nil
}

// TweetReplies returns the direct replies to a tweet (in_reply_to == tweetID),
// from one TweetDetail page. mode is the reply ranking (Relevance/Recency/Likes),
// empty for the op default. A page without the readable tweet gives a
// *FocalError; a withheld reply carries no in_reply_to and is left out.
func (c *XClient) TweetReplies(tweetID, mode string) ([]Tweet, error) {
	all, err := c.tweetDetailTweets(tweetID, mode)
	if err != nil {
		return nil, err
	}
	if err := focalCheck(all, tweetID); err != nil {
		return nil, err
	}
	var out []Tweet
	for _, t := range all {
		if t.InReplyToTweetID == tweetID {
			out = append(out, t)
		}
	}
	return out, nil
}

// tweetDetailTweets fetches and parses one TweetDetail page. A non-empty mode sets
// the reply rankingMode.
func (c *XClient) tweetDetailTweets(tweetID, mode string) ([]Tweet, error) {
	payload, err := c.call("TweetDetail", detailVars(tweetID, mode, ""))
	if err != nil {
		return nil, err
	}
	return parseDetailTweets(payload), nil
}

// detailVars builds TweetDetail variables: the focal tweet, the reply
// rankingMode when mode is set, and the module cursor when cursor is set.
func detailVars(tweetID, mode, cursor string) map[string]any {
	vars := map[string]any{"focalTweetId": tweetID}
	if mode != "" {
		vars["rankingMode"] = mode
	}
	if cursor != "" {
		vars["cursor"] = cursor
	}
	return vars
}

// Retweeters returns the users who reposted a tweet.
func (c *XClient) Retweeters(tweetID string, count int, cursor string) ([]XUser, string, error) {
	return paginate(c, "Retweeters", map[string]any{"tweetId": tweetID},
		parseTimelineUsers, userKey, count, cursor)
}

// ----------------------------- social graph ----------------------------- //

// userGraph paginates a user-list op keyed by userId (followers/following/...).
func (c *XClient) userGraph(op, handle string, count int, cursor string) ([]XUser, string, error) {
	uid, err := c.resolveUID(handle)
	if err != nil {
		return nil, "", err
	}
	return paginate(c, op, map[string]any{"userId": uid}, parseTimelineUsers, userKey, count, cursor)
}

func (c *XClient) Followers(handle string, count int, cursor string) ([]XUser, string, error) {
	return c.userGraph("Followers", handle, count, cursor)
}

func (c *XClient) Following(handle string, count int, cursor string) ([]XUser, string, error) {
	return c.userGraph("Following", handle, count, cursor)
}

func (c *XClient) VerifiedFollowers(handle string, count int, cursor string) ([]XUser, string, error) {
	return c.userGraph("BlueVerifiedFollowers", handle, count, cursor)
}

// FollowersYouKnow returns the followers of a user that the client's account
// follows, so two accounts get different lists for the same user.
func (c *XClient) FollowersYouKnow(handle string, count int, cursor string) ([]XUser, string, error) {
	return c.userGraph("FollowersYouKnow", handle, count, cursor)
}

func (c *XClient) Subscriptions(handle string, count int, cursor string) ([]XUser, string, error) {
	return c.userGraph("UserCreatorSubscriptions", handle, count, cursor)
}

// Affiliates returns a user's business-profile team members. The ops.json entry
// carries the fixed teamName/withVoice variables; only userId is dynamic.
func (c *XClient) Affiliates(handle string, count int, cursor string) ([]XUser, string, error) {
	return c.userGraph("UserBusinessProfileTeamTimeline", handle, count, cursor)
}

// Suggestions returns the account's "who to follow" recommendations. creatorOnly
// limits them to creators; the context variable is itself a JSON-encoded string.
func (c *XClient) Suggestions(creatorOnly bool, count int, cursor string) ([]XUser, string, error) {
	ctx := "{}"
	if creatorOnly {
		ctx = `{"isCreatorOnlyConnectTab":true}`
	}
	return paginate(c, "ConnectTabTimeline", map[string]any{"context": ctx}, parseTimelineUsers, userKey, count, cursor)
}

// OwnLists returns the authenticated account's own lists (account-scoped).
func (c *XClient) OwnLists(count int, cursor string) ([]List, string, error) {
	return paginate(c, "ListsManagementPageTimeline", map[string]any{}, parseListsTimeline, listKey, count, cursor)
}

// Analytics returns the account's raw analytics overview for a time window.
// Metrics and granularity are caller-supplied; the shape varies per metric set,
// so this returns the decoded response as-is.
func (c *XClient) Analytics(fromTime, toTime, granularity string, metrics []string, verifiedFollowers bool) (map[string]any, error) {
	return c.call("AccountOverviewQuery", analyticsVars(fromTime, toTime, granularity, metrics, verifiedFollowers))
}

// allAnalyticsMetrics lists every metric AccountOverviewQuery accepts. It is
// a function so no caller can change a shared default.
func allAnalyticsMetrics() []string {
	return []string{
		"Engagements", "Impressions", "ProfileVisits", "Follows", "Replies",
		"Likes", "Retweets", "Bookmark", "Share", "UrlClicks",
		"CreateTweet", "CreateQuote", "CreateReply", "Unfollows",
	}
}

// analyticsVars builds the AccountOverviewQuery variables. With no metrics
// given it asks for all of them; x.com rejects a null requested_metrics with 422.
func analyticsVars(fromTime, toTime, granularity string, metrics []string, verifiedFollowers bool) map[string]any {
	if len(metrics) == 0 {
		metrics = allAnalyticsMetrics()
	}
	return map[string]any{
		"from_time":               fromTime,
		"to_time":                 toTime,
		"granularity":             granularity,
		"requested_metrics":       metrics,
		"show_verified_followers": verifiedFollowers,
	}
}

// ListMembers returns the members of a list (keyed by listId, not a handle).
func (c *XClient) ListMembers(listID string, count int, cursor string) ([]XUser, string, error) {
	return listPaginate(c, "ListMembers", "members_timeline", listID, parseTimelineUsers, userKey, count, cursor)
}

// ListSubscribers returns the users subscribed to a list.
func (c *XClient) ListSubscribers(listID string, count int, cursor string) ([]XUser, string, error) {
	return listPaginate(c, "ListSubscribers", "subscribers_timeline", listID, parseTimelineUsers, userKey, count, cursor)
}

// UserLists returns the lists a user owns. x.com asks with the owner as both
// the user and the membership target.
func (c *XClient) UserLists(handle string, count int, cursor string) ([]List, string, error) {
	uid, err := c.resolveUID(handle)
	if err != nil {
		return nil, "", err
	}
	vars := map[string]any{"userId": uid, "isListMemberTargetUserId": uid}
	return paginate(c, "ListOwnerships", vars, parseListsTimeline, listKey, count, cursor)
}

// ListMemberships returns the lists a user is a member of (ListMemberships).
// x.com fills about a fifth of the page size it is sent (measured: 3 gave 0-1
// lists, 20 gave 2, 100 gave 18-24); paginate asks for pageSize on every page.
// A list's is_member does not describe this user: x.com reports false for lists
// the user is on.
func (c *XClient) ListMemberships(handle string, count int, cursor string) ([]List, string, error) {
	uid, err := c.resolveUID(handle)
	if err != nil {
		return nil, "", err
	}
	vars := map[string]any{"userId": uid}
	return paginate(c, "ListMemberships", vars, parseListsTimeline, listKey, count, cursor)
}

// SearchCommunities returns the raw community search page for a keyword and the
// next page cursor (empty on the last page). A non-empty cursor is passed through
// unchanged as the cursor variable.
func (c *XClient) SearchCommunities(query, cursor string) (map[string]any, string, error) {
	vars := map[string]any{"query": query}
	if cursor != "" {
		vars["cursor"] = cursor
	}
	payload, err := c.call("CommunitiesSearchQuery", vars)
	if err != nil {
		return nil, "", err
	}
	return payload, communitySearchCursor(payload), nil
}

// communitySearchCursor reads the next page cursor of a community search reply
// from data.communities_search_slice.slice_info.next_cursor.
func communitySearchCursor(payload map[string]any) string {
	return asString(dig(payload, "data", "communities_search_slice", "slice_info", "next_cursor"))
}

// CommunityMembers returns a community's members.
func (c *XClient) CommunityMembers(communityID string, count int, cursor string) ([]XUser, string, error) {
	return paginate(c, "membersSliceTimeline_Query", map[string]any{"communityId": communityID},
		communitySliceUsers("members_slice"), userKey, count, cursor)
}

// CommunityModerators returns a community's moderators.
func (c *XClient) CommunityModerators(communityID string, count int, cursor string) ([]XUser, string, error) {
	return paginate(c, "moderatorsSliceTimeline_Query", map[string]any{"communityId": communityID},
		communitySliceUsers("moderators_slice"), userKey, count, cursor)
}

// communitySliceUsers returns the parser for one community user slice
// (members_slice, moderators_slice). These ops answer with items_results and
// slice_info.next_cursor, not timeline instructions, so parseTimelineUsers finds
// nothing in them.
func communitySliceUsers(slice string) func(map[string]any) ([]XUser, string) {
	return func(payload map[string]any) ([]XUser, string) {
		s := asMap(dig(payload, "data", "communityResults", "result", slice))
		var users []XUser
		for _, it := range asSlice(s["items_results"]) {
			if u := parseUserResult(asMap(asMap(it)["result"])); u != nil && u.RestID != "" {
				users = append(users, *u)
			}
		}
		return users, asString(dig(s, "slice_info", "next_cursor"))
	}
}

// ResolveUID exposes handle/id resolution for the raw request path.
func (c *XClient) ResolveUID(handleOrID string) (string, error) {
	return c.resolveUID(handleOrID)
}

// CallRaw runs one op with the given variables (plus count) and returns the raw
// decoded GQL response, for the raw media type passthrough path. A non-empty cursor
// pages forward. It does not parse or paginate.
func (c *XClient) CallRaw(op string, vars map[string]any, cursor string, count int) (map[string]any, error) {
	v := map[string]any{}
	maps.Copy(v, vars)
	if count > 0 {
		v["count"] = minInt(count, pageSize)
	}
	if cursor != "" {
		v["cursor"] = cursor
	}
	return c.call(op, v)
}
