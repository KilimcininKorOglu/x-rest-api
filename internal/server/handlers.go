package server

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

const (
	defaultCount    = 40
	maxCount        = 200
	maxReadAttempts = 3 // rotation retries on rate-limit walls
)

// errNotFound signals a nil result (e.g. unknown user/tweet) -> HTTP 404.
var errNotFound = errors.New("not found")

// notFoundError is errNotFound with the reason x.com gave for the missing item,
// such as the tombstone sentence of a withheld tweet; errors.Is matches it
// against errNotFound.
type notFoundError struct{ reason string }

func (e notFoundError) Error() string        { return e.reason }
func (e notFoundError) Is(target error) bool { return target == errNotFound }

// notFoundText is the 404 message for an errNotFound: the reason x.com gave,
// else "not found".
func notFoundText(err error) string {
	if nf, ok := errors.AsType[notFoundError](err); ok && nf.reason != "" {
		return nf.reason
	}
	return errNotFound.Error()
}

// errNeedAccount signals an account-scoped read/write without an account -> 400.
var errNeedAccount = errors.New("account required")

// errWritesDisabled signals the global write gate is off -> 403.
var errWritesDisabled = errors.New("writes disabled")

// cursorParam reads ?cursor= (empty = start from the top / auto-paginate).
func cursorParam(r *http.Request) string { return r.URL.Query().Get("cursor") }

// rawParam reads ?raw=true, requesting the unparsed GQL passthrough.
func rawParam(r *http.Request) bool {
	v := r.URL.Query().Get("raw")
	return v == "true" || v == "1"
}

// asRead adapts a typed (items, cursor, err) list result into the readFn shape.
func asRead[T any](items []T, cursor string, err error) (any, string, error) {
	return items, cursor, err
}

// countParam reads ?count=, clamping to [1, maxCount] with a default.
func countParam(r *http.Request) int {
	raw := r.URL.Query().Get("count")
	if raw == "" {
		return defaultCount
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return defaultCount
	}
	if n > maxCount {
		return maxCount
	}
	return n
}

// pickAccount selects the account for a request. X-Account header pins a specific
// account. Account-scoped requests (home/bookmarks/writes) fall back to the key's
// bound account, else errNeedAccount. Otherwise it rotates the pool for op, so an
// account cooling down on op is skipped while it still serves other ops.
func (s *Server) pickAccount(r *http.Request, scoped bool, op string) (store.Account, bool, error) {
	if label := strings.TrimSpace(r.Header.Get("X-Account")); label != "" {
		a, err := s.store.GetAccountByLabel(label)
		return a, true, err
	}
	if scoped {
		if ri := getReqInfo(r); ri != nil && ri.apiKey != nil && ri.apiKey.BoundAccountID != nil {
			a, err := s.store.GetAccount(*ri.apiKey.BoundAccountID)
			return a, true, err
		}
		return store.Account{}, true, errNeedAccount
	}
	a, err := s.pool.Next(op)
	return a, false, err
}

// readFn runs one read against a client and returns the payload plus the next
// pagination cursor ("" when there is none or the endpoint is not paginated).
type readFn func(*xapi.XClient) (any, string, error)

// blockedAccounts serves GET /v1/blocks: the account's blocked users
// (account-scoped, BlockedAccountsAll).
func (s *Server) blockedAccounts(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, true, "BlockedAccountsAll", func(c *xapi.XClient) (any, string, error) {
		return asRead(c.BlockedAccounts(countParam(r), cursorParam(r)))
	})
}

// mutedAccounts serves GET /v1/mutes: the account's muted users
// (account-scoped, MutedAccounts).
func (s *Server) mutedAccounts(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, true, "MutedAccounts", func(c *xapi.XClient) (any, string, error) {
		return asRead(c.MutedAccounts(countParam(r), cursorParam(r)))
	})
}

// followRequests serves GET /v1/follow-requests/incoming and /outgoing: one
// page of the account's pending follow requests (account-scoped).
func (s *Server) followRequests(direction string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.serveRead(w, r, true, "FollowRequests", func(c *xapi.XClient) (any, string, error) {
			return asRead(c.FollowRequests(direction, cursorParam(r)))
		})
	}
}

// followersYouKnow serves GET /v1/users/{handle}/followers-you-know: the user's
// followers that the pinned account follows (FollowersYouKnow). It is
// account-scoped, because the list depends on the account that reads it.
func (s *Server) followersYouKnow(w http.ResponseWriter, r *http.Request) {
	handle, count, cursor := chi.URLParam(r, "handle"), countParam(r), cursorParam(r)
	s.serveRead(w, r, true, "FollowersYouKnow", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return s.rawUID(c, "FollowersYouKnow", handle, cursor, count)
		}
		return asRead(c.FollowersYouKnow(handle, count, cursor))
	})
}

// userArticles serves GET /v1/users/{handle}/articles: a user's long-form
// Articles. It is account-scoped for both lifecycles, because x.com's
// ArticleEntitiesSlice only returns the authenticated account's own Articles; pin
// your own account and pass your own handle. ?lifecycle=Published (default) or
// Draft.
func (s *Server) userArticles(w http.ResponseWriter, r *http.Request) {
	handle := chi.URLParam(r, "handle")
	lifecycle := r.URL.Query().Get("lifecycle")
	if lifecycle == "" {
		lifecycle = "Published"
	}
	s.serveRead(w, r, true, "ArticleEntitiesSlice", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawForUser(c, "ArticleEntitiesSlice", handle, func(uid string) map[string]any {
				return map[string]any{"userId": uid, "lifecycle": lifecycle}
			}, cursorParam(r), countParam(r))
		}
		return asRead(c.UserArticles(handle, lifecycle, countParam(r), cursorParam(r)))
	})
}

// hashflags serves GET /v1/hashflags: the active hashflag emojis (hashmojis).
// It is not account-scoped, because the list is global.
func (s *Server) hashflags(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "Hashflags", func(c *xapi.XClient) (any, string, error) {
		hf, err := c.Hashflags()
		return asRead(hf, "", err)
	})
}

// liveSpaces serves GET /v1/spaces/live: currently-live Spaces from the account's
// network (account-scoped, Fleetline).
func (s *Server) liveSpaces(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, true, "Fleetline", func(c *xapi.XClient) (any, string, error) {
		sp, err := c.LiveSpaces()
		return asRead(sp, "", err)
	})
}

// sidebarTrends serves GET /v1/trends/sidebar: the personalized "What's
// happening" trends (ExploreSidebar). raw=true returns the upstream payload.
func (s *Server) sidebarTrends(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "ExploreSidebar", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "ExploreSidebar", map[string]any{}, "", 0)
		}
		tr, err := c.SidebarTrends()
		return asRead(tr, "", err)
	})
}

// explore serves GET /v1/explore: the trends on the personalized Explore "For
// You" page (ExplorePage), including AI "Today's News" stories. raw=true returns
// the full upstream page (tweets and users included) and paginates.
func (s *Server) explore(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "ExplorePage", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "ExplorePage", map[string]any{}, cursorParam(r), countParam(r))
		}
		tr, err := c.ExploreTrends()
		return asRead(tr, "", err)
	})
}

// accountAnalytics serves GET /v1/analytics/overview: the authenticated
// account's analytics overview (account-scoped, accountOverviewDailyQuery).
// ?from and ?to bound the current window (RFC3339 or unix-ms; default the last
// 28 days). raw=true returns the upstream payload with its full daily series.
func (s *Server) accountAnalytics(w http.ResponseWriter, r *http.Request) {
	from, to := analyticsRange(r)
	s.serveRead(w, r, true, "accountOverviewDailyQuery", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "accountOverviewDailyQuery", xapi.AnalyticsVars(from, to), "", 0)
		}
		a, err := c.AccountAnalytics(from, to)
		return a, "", err
	})
}

// analyticsRange resolves the ?from/?to window, defaulting to the last 28 days.
func analyticsRange(r *http.Request) (time.Time, time.Time) {
	to := parseTimeParam(r.URL.Query().Get("to"), time.Now().UTC())
	from := parseTimeParam(r.URL.Query().Get("from"), to.AddDate(0, 0, -28))
	return from, to
}

// parseTimeParam reads a time query value as unix-ms or RFC3339, else def.
func parseTimeParam(s string, def time.Time) time.Time {
	if s == "" {
		return def
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.UnixMilli(ms).UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC()
	}
	return def
}

// hiddenReplies serves GET /v1/tweets/{id}/hidden: the hidden replies under the
// account's tweet (account-scoped, ModeratedTimeline).
func (s *Server) hiddenReplies(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, true, "ModeratedTimeline", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "ModeratedTimeline", map[string]any{"rootTweetId": id}, cursorParam(r), countParam(r))
		}
		return asRead(c.ModeratedReplies(id, countParam(r), cursorParam(r)))
	})
}

// tweetQuotes serves GET /v1/tweets/{id}/quotes: tweets quoting the given tweet,
// via the quoted_tweet_id: search operator (no dedicated op exists).
func (s *Server) tweetQuotes(w http.ResponseWriter, r *http.Request) {
	query := "quoted_tweet_id:" + chi.URLParam(r, "id")
	s.serveRead(w, r, false, "SearchTimeline", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "SearchTimeline", searchRawVars(query, "Latest"), cursorParam(r), countParam(r))
		}
		return asRead(c.Search(query, "Latest", countParam(r), cursorParam(r)))
	})
}

// userMentions serves GET /v1/users/{handle}/mentions: tweets mentioning the user,
// via an @handle search (no dedicated per-user mentions op exists).
func (s *Server) userMentions(w http.ResponseWriter, r *http.Request) {
	handle := chi.URLParam(r, "handle")
	s.serveRead(w, r, false, "SearchTimeline", func(c *xapi.XClient) (any, string, error) {
		u, err := lookupUser(c, handle)
		if err != nil || u == nil {
			return asRead[xapi.Tweet](nil, "", err)
		}
		if rawParam(r) {
			return rawByVars(c, "SearchTimeline", searchRawVars("@"+u.ScreenName, "Latest"), cursorParam(r), countParam(r))
		}
		return asRead(c.Search("@"+u.ScreenName, "Latest", countParam(r), cursorParam(r)))
	})
}

// accountMe serves GET /v1/account/me: the authenticated account's own profile
// (account-scoped, Viewer).
func (s *Server) accountMe(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, true, "Viewer", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "Viewer", map[string]any{}, "", 0)
		}
		u, err := c.Me()
		if err == nil && u == nil {
			return nil, "", errNotFound
		}
		return u, "", err
	})
}

// serveRead runs a read against a chosen account, rotating on rate-limit walls
// when the account is not pinned, and writing the JSON response. op is the
// endpoint's primary GraphQL op, used for per-op account selection and locking.
func (s *Server) serveRead(w http.ResponseWriter, r *http.Request, scoped bool, op string, do readFn) {
	s.serveReadPub(w, r, scoped, op, do, nil)
}

// serveReadPub is serveRead with an optional public no-auth fallback (pub), used
// when the account pool is exhausted or an authed read is rejected (401/403) and
// the operator enabled it. pub is nil for endpoints FxTwitter cannot serve.
func (s *Server) serveReadPub(w http.ResponseWriter, r *http.Request, scoped bool, op string, do readFn, pub func() (any, error)) {
	var lastErr error
	for range maxReadAttempts {
		acct, pinned, err := s.pickAccount(r, scoped, op)
		if err != nil {
			if s.tryPublic(w, r, pub) {
				return
			}
			s.failPick(w, r, err)
			return
		}
		setAccount(r, acct.ID)
		cli := xapi.NewClientFor(s.sess, toXAPI(acct))
		payload, cur, err := do(cli)
		s.pool.Observe(acct.ID, op, cli.RateLimit())
		if err == nil {
			s.markAccountUsed(acct.ID)
			writeResult(w, r, payload, cur)
			return
		}
		if errors.Is(err, errNotFound) {
			recordErr(r, err)
			writeError(w, http.StatusNotFound, notFoundText(err))
			return
		}
		if up := asUpstream(err); up != nil {
			if retry := s.handleUpstream(w, r, up, acct.ID, op, pinned, cli.RateLimit(), pub); retry {
				lastErr = err
				continue
			}
			return
		}
		if s.rotateOnTransport(err, acct.ID, op, pinned) {
			lastErr = err
			continue
		}
		fail(w, r, err)
		return
	}
	if s.tryPublic(w, r, pub) {
		return
	}
	fail(w, r, lastErr)
}

// rotateOnTransport reports whether a read should move to the next account
// because x.com could not be reached through this one (a dead proxy or
// network), and then locks the account on op. A pinned read names its account,
// so it gets the error instead.
func (s *Server) rotateOnTransport(err error, id int64, op string, pinned bool) bool {
	if _, ok := errors.AsType[*xapi.TransportError](err); !ok || pinned {
		return false
	}
	s.pool.FailTransport(id, op)
	return true
}

// rawUID serves the ?raw=true passthrough for a userId-keyed op: it resolves the
// handle to an id, then returns the unparsed GQL page.
func (s *Server) rawUID(c *xapi.XClient, op, handle, cursor string, count int) (any, string, error) {
	return rawForUser(c, op, handle, func(uid string) map[string]any {
		return map[string]any{"userId": uid}
	}, cursor, count)
}

// rawForUser serves the ?raw=true passthrough for an op keyed by a user id: it
// resolves the handle to an id, then returns the unparsed GQL page for the
// variables vars builds from that id.
func rawForUser(c *xapi.XClient, op, handle string, vars func(uid string) map[string]any, cursor string, count int) (any, string, error) {
	uid, err := c.ResolveUID(handle)
	if err != nil {
		return nil, "", err
	}
	return rawByVars(c, op, vars(uid), cursor, count)
}

// rawByVars serves the ?raw=true passthrough for an op with fixed variables. A
// reply with errors and no data comes back from CallRaw as an error, never a 200.
func rawByVars(c *xapi.XClient, op string, vars map[string]any, cursor string, count int) (any, string, error) {
	m, err := c.CallRaw(op, vars, cursor, count)
	return m, "", err
}

// lockOp returns the op to lock on failure: the exact failing op from the
// upstream error when present, else the endpoint's primary op. This matters for
// handlers that run more than one op (e.g. a handle lookup before the timeline).
func lockOp(primary string, up *xapi.UpstreamError) string {
	if up != nil && up.Op != "" {
		return up.Op
	}
	return primary
}

// upstreamKind classifies an x.com failure so the pool can react correctly.
type upstreamKind int

const (
	kindOther         upstreamKind = iota
	kindBan                        // bad/expired cookies or access denied -> disable account
	kindRateLimit                  // per-op rate limit -> cool the account for the op
	kindFeaturesStale              // GraphQL features/queryId outdated -> refresh
	kindTransient                  // load shed / transport blip -> retry
	kindHTMLBlock                  // anti-bot/Cloudflare HTML -> abort
)

// classifyUpstream maps an upstream error plus rate-limit headers to a kind.
func classifyUpstream(up *xapi.UpstreamError, rl *xapi.RateLimit) upstreamKind {
	switch {
	case up.HTML:
		return kindHTMLBlock
	case isBanned(up, rl):
		return kindBan
	case up.Code == 336 || up.QueryNotFound():
		return kindFeaturesStale
	case up.Code == -1:
		return kindTransient
	case isRateLimited(up, rl):
		return kindRateLimit
	}
	return kindOther
}

// isBanned reports whether the error means bad/expired cookies, denied access or
// a suspended account (code 64, which x.com answers to every request of it), so
// the account must be disabled rather than merely cooled down. Code 88 counts
// as a ban only while budget remains, because a real rate limit exhausts it.
func isBanned(up *xapi.UpstreamError, rl *xapi.RateLimit) bool {
	switch {
	case up.Code == 32 || up.Code == 326 || up.Code == codeSuspended:
		return true
	case up.Code == 88 && rl != nil && rl.Remaining > 0:
		return true
	case up.Status == 403 && up.Msg == "OK":
		return true
	}
	return false
}

// isRateLimited reports whether the op should cool down for this account. A 404
// counts, because x.com answers a throttled read that way, and so does a search
// x.com refused for this account inside a 200 reply.
func isRateLimited(up *xapi.UpstreamError, rl *xapi.RateLimit) bool {
	return up.Refused || up.Status == 429 || up.Status == 404 || up.Code == 88 ||
		(rl != nil && rl.Remaining == 0)
}

// rlStatus normalises the status used for a per-op cooldown (429 or 404).
func rlStatus(up *xapi.UpstreamError) int {
	if up.Status == 404 {
		return 404
	}
	return 429
}

// codeSuspended is x.com's error code for a suspended account (403).
const codeSuspended = 64

// suspendedPrefix starts the disable reason of a suspended account, so the
// panel tells it apart from expired cookies.
const suspendedPrefix = "suspended by x.com: "

// banReason renders a short reason recorded when an account is auto-disabled.
func banReason(up *xapi.UpstreamError) string {
	reason := fmt.Sprintf("x.com code %d: %s (http %d)", up.Code, up.Msg, up.Status)
	if up.Code == codeSuspended {
		return suspendedPrefix + reason
	}
	return reason
}

// markAccountUsed records a successful use, which also bumps the daily request
// count the cap reads. The answer is already decided, so a failed write is logged
// instead of failing it; otherwise the cap would undercount without a trace.
func (s *Server) markAccountUsed(id int64) {
	if err := s.store.MarkAccountUsed(id); err != nil {
		log.Printf("server: mark account %d used: %v", id, err)
	}
}

// markAPIKeyUsed records the key's last use; a failed write is logged and the
// request goes on, because the key itself was valid.
func (s *Server) markAPIKeyUsed(id int64) {
	if err := s.store.MarkAPIKeyUsed(id); err != nil {
		log.Printf("server: mark API key %d used: %v", id, err)
	}
}

// disableBanned turns off an account x.com refused. The upstream call has already
// run, so a failed store write must not change the response; it is logged, because
// otherwise a banned account stays enabled with no trace.
func (s *Server) disableBanned(id int64, up *xapi.UpstreamError) {
	if err := s.store.DisableAccount(id, banReason(up)); err != nil {
		log.Printf("server: disable banned account %d: %v", id, err)
	}
}

// upstreamOutcome is the terminal disposition of an upstream error after its pool
// and account side effects have been applied.
type upstreamOutcome int

const (
	outcomeRetry     upstreamOutcome = iota // rotate to another account
	outcomeFail                             // write the upstream error
	outcomeHTMLBlock                        // write a 502 anti-bot/HTML block
)

// applyUpstreamEffect performs the pool/account side effects for an upstream error
// (disable a banned account, cool a rate-limited op, refresh stale features) and
// returns how the caller should finish: retry to rotate, fail to write the error,
// or a dedicated HTML-block response. It writes no response; handleUpstream
// renders the body.
func (s *Server) applyUpstreamEffect(up *xapi.UpstreamError, accountID int64, op string, pinned bool, rl *xapi.RateLimit) upstreamOutcome {
	switch classifyUpstream(up, rl) {
	case kindBan:
		s.disableBanned(accountID, up)
		if !pinned {
			return outcomeRetry
		}
	case kindRateLimit:
		if !pinned {
			s.pool.Fail(accountID, lockOp(op, up), rlStatus(up))
			return outcomeRetry
		}
	case kindFeaturesStale:
		s.triggerRefresh()
	case kindTransient:
		if !pinned {
			return outcomeRetry
		}
	case kindHTMLBlock:
		return outcomeHTMLBlock
	}
	return outcomeFail
}

// handleUpstream classifies an upstream error and either handles it terminally
// (writing the response) or returns retry=true to rotate to another account. A
// ban disables the account; a rate limit cools it for the op; stale features
// trigger a queryId refresh; a transient error retries.
func (s *Server) handleUpstream(w http.ResponseWriter, r *http.Request, up *xapi.UpstreamError, accountID int64, op string, pinned bool, rl *xapi.RateLimit, pub func() (any, error)) bool {
	switch s.applyUpstreamEffect(up, accountID, op, pinned, rl) {
	case outcomeRetry:
		return true
	case outcomeHTMLBlock:
		recordErr(r, up)
		writeError(w, http.StatusBadGateway, "upstream returned an anti-bot/HTML block; try again later")
		return false
	}
	if (up.Status == 401 || up.Status == 403) && s.tryPublic(w, r, pub) {
		return false
	}
	fail(w, r, up)
	return false
}

// tryPublic runs the public fallback when enabled; returns true if it answered.
func (s *Server) tryPublic(w http.ResponseWriter, r *http.Request, pub func() (any, error)) bool {
	if pub == nil || !s.store.GetSettingBool(store.SettingPublicFallback, false) {
		return false
	}
	payload, err := pub()
	if err != nil {
		recordErr(r, err)
		return false
	}
	writeData(w, payload)
	return true
}

// failPick maps an account-selection error to a status.
func (s *Server) failPick(w http.ResponseWriter, r *http.Request, err error) {
	recordErr(r, err)
	if errors.Is(err, errNeedAccount) {
		writeError(w, http.StatusBadRequest, "this endpoint needs a specific account: send X-Account or bind the API key to an account")
		return
	}
	writeError(w, http.StatusServiceUnavailable, err.Error())
}

// asUpstream extracts an *xapi.UpstreamError if present.
func asUpstream(err error) *xapi.UpstreamError {
	up, _ := errors.AsType[*xapi.UpstreamError](err)
	return up
}

// recordErr stores an error message on the request for logging.
func recordErr(r *http.Request, err error) {
	if ri := getReqInfo(r); ri != nil && ri.errMsg == "" {
		ri.errMsg = err.Error()
	}
}

// ---- read handlers ---------------------------------------------------------- //

func (s *Server) getUser(w http.ResponseWriter, r *http.Request) {
	handle := chi.URLParam(r, "handle")
	// The credential-free tiers resolve a profile by screen_name, so skip the
	// fallback for numeric ids.
	var pub func() (any, error)
	if !allDigits(handle) {
		pub = func() (any, error) { return s.sess.PublicUser(handle) }
	}
	s.serveReadPub(w, r, false, "UserByScreenName", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawUserResult(c, handle)
		}
		u, err := lookupUser(c, handle)
		if err == nil && u == nil {
			return nil, "", errNotFound
		}
		return u, "", err
	}, pub)
}

// syndicationProfile serves x.com's embedded profile timeline. It uses no
// account, so it never rotates, locks or disables one.
func (s *Server) syndicationProfile(w http.ResponseWriter, r *http.Request) {
	tweets, err := s.sess.SyndicationProfile(chi.URLParam(r, "handle"))
	if err != nil {
		fail(w, r, err)
		return
	}
	writeResult(w, r, tweets, "")
}

// rawUserResult serves the ?raw=true profile passthrough, choosing UserByRestId
// for a numeric handle and UserByScreenName otherwise.
func rawUserResult(c *xapi.XClient, handle string) (any, string, error) {
	if allDigits(handle) {
		return rawByVars(c, "UserByRestId", map[string]any{"userId": handle}, "", 1)
	}
	return rawByVars(c, "UserByScreenName", map[string]any{"screen_name": handle}, "", 1)
}

// lookupUser resolves a profile by numeric id (UserByRestId) or handle
// (UserByScreenName).
func lookupUser(c *xapi.XClient, handle string) (*xapi.XUser, error) {
	if allDigits(handle) {
		return c.GetUserByID(handle)
	}
	return c.GetUser(handle)
}

func allDigits(s string) bool {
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

// readTweets adapts a tweet-list client method into a read handler. op is the
// primary GraphQL op, threaded through for per-op account selection and locking.
// The handle-keyed endpoints support ?cursor= (manual paging) and ?raw=true.
func (s *Server) readTweets(param, op string, fn func(*xapi.XClient, string, int, string) ([]xapi.Tweet, string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		arg, count, cursor := chi.URLParam(r, param), countParam(r), cursorParam(r)
		s.serveRead(w, r, false, op, func(c *xapi.XClient) (any, string, error) {
			if rawParam(r) {
				return s.rawUID(c, op, arg, cursor, count)
			}
			return asRead(fn(c, arg, count, cursor))
		})
	}
}

// rssTweets adapts a keyed tweet-list client method into an RSS feed handler. It
// skips the raw/csv branches: writeResult renders the feed when the path ends in
// /rss. The cursor is empty, so the feed is the first page only.
func (s *Server) rssTweets(param, op string, fn func(*xapi.XClient, string, int, string) ([]xapi.Tweet, string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		arg, count := chi.URLParam(r, param), countParam(r)
		s.serveRead(w, r, false, op, func(c *xapi.XClient) (any, string, error) {
			return asRead(fn(c, arg, count, ""))
		})
	}
}

// searchRSS runs the search query and renders the tweets as an RSS feed.
func (s *Server) searchRSS(w http.ResponseWriter, r *http.Request) {
	built, err := buildSearchQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "provide q or at least one search filter")
		return
	}
	count := countParam(r)
	s.serveRead(w, r, false, "SearchTimeline", func(c *xapi.XClient) (any, string, error) {
		return asRead(c.Search(built, "Latest", count, ""))
	})
}

// readUsers adapts a handle-keyed user-list client method into a read handler.
func (s *Server) readUsers(param, op string, fn func(*xapi.XClient, string, int, string) ([]xapi.XUser, string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		arg, count, cursor := chi.URLParam(r, param), countParam(r), cursorParam(r)
		s.serveRead(w, r, false, op, func(c *xapi.XClient) (any, string, error) {
			if rawParam(r) {
				return s.rawUID(c, op, arg, cursor, count)
			}
			return asRead(fn(c, arg, count, cursor))
		})
	}
}

// readUsersID adapts an id-keyed user-list client method (list members, community
// members/moderators) into a read handler. varKey is the GraphQL variable name for
// the raw path, because these ops key on listId/communityId, not a resolved userId.
func (s *Server) readUsersID(param, op, varKey string, fn func(*xapi.XClient, string, int, string) ([]xapi.XUser, string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		arg, count, cursor := chi.URLParam(r, param), countParam(r), cursorParam(r)
		s.serveRead(w, r, false, op, func(c *xapi.XClient) (any, string, error) {
			if rawParam(r) {
				return rawByVars(c, op, map[string]any{varKey: arg}, cursor, count)
			}
			return asRead(fn(c, arg, count, cursor))
		})
	}
}

// userAbout returns the flat AboutAccountQuery result (account origin, username
// history, identity verification). ?raw=true returns the unparsed GraphQL.
func (s *Server) userAbout(w http.ResponseWriter, r *http.Request) {
	handle := strings.TrimPrefix(chi.URLParam(r, "handle"), "@")
	s.serveRead(w, r, false, "AboutAccountQuery", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "AboutAccountQuery", map[string]any{"screenName": handle}, "", 0)
		}
		a, err := c.UserAbout(handle)
		if err == nil && a == nil {
			return nil, "", errNotFound
		}
		return a, "", err
	})
}

// userXChat serves a user's XChat status. It has no raw form: x.com's reply
// carries the user's public keys.
func (s *Server) userXChat(w http.ResponseWriter, r *http.Request) {
	handle := chi.URLParam(r, "handle")
	s.serveRead(w, r, false, "GetPublicKeysQuery", func(c *xapi.XClient) (any, string, error) {
		st, err := c.XChatStatus(handle)
		return st, "", err
	})
}

// userOriginals serves a user's own posts without reposts. ?sort=popular asks
// x.com for the most-liked order; any other non-empty sort is refused before
// x.com is asked.
func (s *Server) userOriginals(w http.ResponseWriter, r *http.Request) {
	popular, ok := popularSort(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "sort must be popular or left out")
		return
	}
	handle, count, cursor := chi.URLParam(r, "handle"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "UserOriginalsTimeline", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawForUser(c, "UserOriginalsTimeline", handle, func(uid string) map[string]any {
				return xapi.OriginalsVars(uid, popular)
			}, cursor, count)
		}
		return asRead(c.UserOriginals(handle, popular, count, cursor))
	})
}

// popularSort reads ?sort= on the posts-only route: popular is true for
// "popular", and ok is false for any other non-empty value.
func popularSort(r *http.Request) (popular, ok bool) {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort"))) {
	case "":
		return false, true
	case "popular":
		return true, true
	}
	return false, false
}

// sortMode maps ?sort=relevance|recency|likes to x.com's rankingMode, "" for the
// op default.
func sortMode(r *http.Request) string {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sort"))) {
	case "relevance":
		return "Relevance"
	case "recency":
		return "Recency"
	case "likes":
		return "Likes"
	}
	return ""
}

// listBySlug resolves a list by owner handle + slug.
func (s *Server) listBySlug(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	owner, slug := q.Get("owner"), q.Get("slug")
	if owner == "" || slug == "" {
		writeError(w, http.StatusBadRequest, "provide owner and slug")
		return
	}
	s.serveRead(w, r, false, "ListBySlug", func(c *xapi.XClient) (any, string, error) {
		l, err := c.ListBySlug(owner, slug)
		return l, "", err
	})
}

// listInfo returns a list's metadata (ListByRestId): name, description and
// member/subscriber counts. An id x.com has no list for is a 404. The
// route row wraps it in numericID, so id is always a numeric id here.
func (s *Server) listInfo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "ListByRestId", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "ListByRestId", map[string]any{"listId": id}, "", 0)
		}
		l, err := c.ListInfo(id)
		if err == nil && l == nil {
			return nil, "", errNotFound
		}
		return l, "", err
	})
}

// notifications returns the raw NotificationsTimeline result. It is account-scoped
// (the logged-in account's own notifications), so it needs a specific account.
func (s *Server) notifications(w http.ResponseWriter, r *http.Request) {
	count, cursor := countParam(r), cursorParam(r)
	s.serveRead(w, r, true, "NotificationsTimeline", func(c *xapi.XClient) (any, string, error) {
		return rawByVars(c, "NotificationsTimeline", map[string]any{}, cursor, count)
	})
}

// communityInfo returns a Community's details from CommunityByRestId. An id
// x.com has no Community for is a 404; its raw reply stays x.com's 200.
func (s *Server) communityInfo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "CommunityByRestId", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "CommunityByRestId", map[string]any{"communityId": id}, "", 0)
		}
		cm, err := c.CommunityInfo(id)
		if err == nil && cm == nil {
			return nil, "", errNotFound
		}
		return cm, "", err
	})
}

// searchCommunities serves the raw community search for ?q. An empty keyword is
// refused here instead of spending an upstream call.
func (s *Server) searchCommunities(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "q is required")
		return
	}
	cursor := cursorParam(r)
	s.serveRead(w, r, false, "CommunitiesSearchQuery", func(c *xapi.XClient) (any, string, error) {
		return c.SearchCommunities(q, cursor)
	})
}

// searchCommunityPosts searches the posts of every Community. A blank q and a
// product other than Top or Latest are refused before any account is picked.
func (s *Server) searchCommunityPosts(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "q is required")
		return
	}
	product := r.URL.Query().Get("product")
	op, ok := xapi.CommunityPostSearchOp(product)
	if !ok {
		writeError(w, http.StatusBadRequest, "product must be Top or Latest")
		return
	}
	count, cursor := countParam(r), cursorParam(r)
	s.serveRead(w, r, false, op, func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, op, map[string]any{"rawQuery": q}, cursor, count)
		}
		return asRead(c.SearchCommunityPosts(q, product, count, cursor))
	})
}

// trendTimelineIDs maps a trend category to x.com's base64 timeline id, as the
// ExplorePage reply lists it (explore_page.body.timelines[].timeline.id). The
// padding is part of the id: without it x.com answers "Internal server error".
var trendTimelineIDs = map[string]string{
	"trending":      "VGltZWxpbmU6DAC2CwABAAAACHRyZW5kaW5nAAA=",
	"news":          "VGltZWxpbmU6DAC2CwABAAAABG5ld3MAAA==",
	"sport":         "VGltZWxpbmU6DAC2CwABAAAABnNwb3J0cwAA",
	"entertainment": "VGltZWxpbmU6DAC2CwABAAAADWVudGVydGFpbm1lbnQAAA==",
}

// trends returns the raw GenericTimelineById result for a category (default
// trending). An unknown category is passed through as a literal timeline id.
func (s *Server) trends(w http.ResponseWriter, r *http.Request) {
	cat := r.URL.Query().Get("category")
	tid, ok := trendTimelineIDs[cat]
	if !ok {
		tid = trendTimelineIDs["trending"]
		if cat != "" {
			tid = cat
		}
	}
	count, cursor := countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "GenericTimelineById", func(c *xapi.XClient) (any, string, error) {
		return rawByVars(c, "GenericTimelineById", map[string]any{"timelineId": tid}, cursor, count)
	})
}

func (s *Server) getTweet(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	// No credential-free tier serves a reply thread, so the fallback yields
	// {tweet, replies: []}.
	pub := func() (any, error) {
		tw, err := s.sess.PublicTweet(id)
		if err != nil {
			return nil, err
		}
		return &xapi.TweetThread{Tweet: tw, Replies: []xapi.Tweet{}}, nil
	}
	s.serveReadPub(w, r, false, "TweetDetail", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "TweetDetail", map[string]any{"focalTweetId": id}, "", 0)
		}
		th, err := c.GetTweet(id)
		if err != nil {
			return nil, "", err
		}
		return th, "", focalErr(th)
	}, pub)
}

// focalErr reports a TweetDetail page without a readable focal tweet as
// errNotFound. A withheld focal tweet (protected account) gives x.com's
// tombstone sentence as the reason; a deleted or unknown id gives none, because
// x.com answers both with the same empty entry.
func focalErr(th *xapi.TweetThread) error {
	switch {
	case th.Tweet == nil:
		return errNotFound
	case th.Tweet.Tombstone != "":
		return notFoundError{th.Tweet.Tombstone}
	}
	return nil
}

func (s *Server) getTweetResult(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	pub := func() (any, error) { return s.sess.PublicTweet(id) }
	s.serveReadPub(w, r, false, "TweetResultByRestId", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "TweetResultByRestId", map[string]any{"tweetId": id}, "", 0)
		}
		tw, err := c.GetTweetResult(id)
		if err == nil && tw == nil {
			return nil, "", errNotFound
		}
		return tw, "", err
	}, pub)
}

func (s *Server) getRetweeters(w http.ResponseWriter, r *http.Request) {
	id, count, cursor := chi.URLParam(r, "id"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "Retweeters", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "Retweeters", map[string]any{"tweetId": id}, cursor, count)
		}
		return asRead(c.Retweeters(id, count, cursor))
	})
}

// idsParam reads a comma-separated ?ids= list into a trimmed, non-empty slice.
// csvParam splits a comma-separated query parameter, trimming blanks.
func csvParam(r *http.Request, key string) []string {
	var out []string
	for p := range strings.SplitSeq(r.URL.Query().Get(key), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func idsParam(r *http.Request) []string { return csvParam(r, "ids") }

// badIDsParam answers 400 and reports true when an ?ids= value is not a numeric
// id. x.com fails a whole UsersByRestIds or TweetResultsByRestIds batch on one
// value that does not parse as int64, so the valid ids would come back empty.
func badIDsParam(w http.ResponseWriter, ids []string) bool {
	for _, id := range ids {
		if !validID(id) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("ids must be comma-separated numeric ids; %q is not one", id))
			return true
		}
	}
	return false
}

// validID reports whether s is a decimal id x.com can parse: digits only, in
// the int64 range.
func validID(s string) bool {
	if !allDigits(s) {
		return false
	}
	_, err := strconv.ParseInt(s, 10, 64)
	return err == nil
}

// numericID answers 400 before any account is picked when the {id} path value
// is not a numeric id. x.com answers such an id with no data, which a read would
// otherwise pass on as an empty 200 or a 502.
func numericID(what string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if id := chi.URLParam(r, "id"); !validID(id) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%s id must be a numeric id; %q is not one", what, id))
			return
		}
		h(w, r)
	}
}

// userID returns just the id<->username mapping for one user (handle or numeric).
func (s *Server) userID(w http.ResponseWriter, r *http.Request) {
	handle := chi.URLParam(r, "handle")
	s.serveRead(w, r, false, "UserByScreenName", func(c *xapi.XClient) (any, string, error) {
		u, err := lookupUser(c, handle)
		if err != nil {
			return nil, "", err
		}
		if u == nil {
			return nil, "", errNotFound
		}
		return xapi.UserIdentity{ID: u.RestID, Username: u.ScreenName}, "", nil
	})
}

// usersResolve maps many users to {id, username}. ?ids= resolves numeric ids to
// usernames (one UsersByRestIds call); ?handles= resolves @handles to ids (one
// UsersByScreenNames call).
func (s *Server) usersResolve(w http.ResponseWriter, r *http.Request) {
	ids, handles := idsParam(r), csvParam(r, "handles")
	if len(ids) == 0 && len(handles) == 0 {
		writeError(w, http.StatusBadRequest, "provide ids or handles (comma-separated)")
		return
	}
	if badIDsParam(w, ids) {
		return
	}
	if len(ids) > 0 {
		s.serveRead(w, r, false, "UsersByRestIds", func(c *xapi.XClient) (any, string, error) {
			out, err := c.IdentitiesByIDs(ids)
			return out, "", err
		})
		return
	}
	s.serveRead(w, r, false, "UsersByScreenNames", func(c *xapi.XClient) (any, string, error) {
		out, err := c.ResolveHandles(handles)
		return out, "", err
	})
}

// usersByIDs looks up many profiles in one call. ?ids= uses UsersByRestIds;
// ?handles= uses UsersByScreenNames.
func (s *Server) usersByIDs(w http.ResponseWriter, r *http.Request) {
	ids, handles := idsParam(r), csvParam(r, "handles")
	if len(ids) == 0 && len(handles) == 0 {
		writeError(w, http.StatusBadRequest, "provide ids or handles (comma-separated)")
		return
	}
	if badIDsParam(w, ids) {
		return
	}
	if len(ids) == 0 {
		s.serveRead(w, r, false, "UsersByScreenNames", func(c *xapi.XClient) (any, string, error) {
			u, err := c.ProfilesByHandles(handles)
			return u, "", err
		})
		return
	}
	s.serveRead(w, r, false, "UsersByRestIds", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "UsersByRestIds", map[string]any{"userIds": ids}, "", 0)
		}
		u, err := c.UsersByIDs(ids)
		return u, "", err
	})
}

// usersLatest returns the most recent tweet of each user. ?ids= and ?handles= are
// both accepted (UserTweets resolves either); one lookup per user.
func (s *Server) usersLatest(w http.ResponseWriter, r *http.Request) {
	users := append(idsParam(r), csvParam(r, "handles")...)
	if len(users) == 0 {
		writeError(w, http.StatusBadRequest, "provide ids or handles (comma-separated)")
		return
	}
	s.serveRead(w, r, false, "UserTweets", func(c *xapi.XClient) (any, string, error) {
		t, err := c.LatestTweets(users)
		return t, "", err
	})
}

// tweetsByIDs looks up many tweets in one call (TweetResultsByRestIds).
func (s *Server) tweetsByIDs(w http.ResponseWriter, r *http.Request) {
	ids := idsParam(r)
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "missing required query parameter ids (comma-separated numeric ids)")
		return
	}
	if badIDsParam(w, ids) {
		return
	}
	s.serveRead(w, r, false, "TweetResultsByRestIds", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "TweetResultsByRestIds", map[string]any{"tweetIds": ids}, "", 0)
		}
		tw, err := c.TweetsByIDs(ids)
		return tw, "", err
	})
}

// getLikers returns the users who liked a tweet (Favoriters).
func (s *Server) getLikers(w http.ResponseWriter, r *http.Request) {
	id, count, cursor := chi.URLParam(r, "id"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "Favoriters", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "Favoriters", map[string]any{"tweetId": id}, cursor, count)
		}
		return asRead(c.Favoriters(id, count, cursor))
	})
}

// tweetHistory returns the raw TweetEditHistory result (edit versions). Served raw
// because the edit-history shape is not the standard timeline.
func (s *Server) tweetHistory(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "TweetEditHistory", func(c *xapi.XClient) (any, string, error) {
		return rawByVars(c, "TweetEditHistory", map[string]any{"tweetId": id}, "", 0)
	})
}

// tweetTranslation returns a tweet's translation into ?lang= (English when
// absent). The id and lang become part of the upstream URL path, so a
// non-numeric id or a lang that is not a language code is a 400 before any
// account is used.
func (s *Server) tweetTranslation(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !allDigits(id) {
		writeError(w, http.StatusBadRequest, "tweet id must be numeric")
		return
	}
	lang := langParam(r)
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("source"))) {
	case "", "google":
		s.googleTranslation(w, r, id, lang)
	case "grok":
		s.grokTweetTranslation(w, r, id, lang)
	default:
		writeError(w, http.StatusBadRequest, "source must be google or grok")
	}
}

// googleTranslation serves the web client's "Translate post" translation.
func (s *Server) googleTranslation(w http.ResponseWriter, r *http.Request, id, lang string) {
	if lang != "" && !xapi.ValidTranslationLang(lang) {
		writeError(w, http.StatusBadRequest, "lang must be a language code such as de or pt-br")
		return
	}
	s.serveRead(w, r, false, "TranslateTweet", func(c *xapi.XClient) (any, string, error) {
		t, err := c.TranslateTweet(id, lang)
		return t, "", translationErr(err)
	})
}

// translationErr maps a missing tweet to errNotFound, so the client gets a 404
// instead of a 502 and no account is cooled down for it.
func translationErr(err error) error {
	if errors.Is(err, xapi.ErrTweetNotFound) {
		return errNotFound
	}
	return err
}

// commaVals reads a comma-separated query param into a trimmed, non-empty slice.
func commaVals(r *http.Request, name string) []string {
	var out []string
	for p := range strings.SplitSeq(r.URL.Query().Get(name), ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// boolVal reads a truthy query param (true/1/yes/on).
func boolVal(r *http.Request, name string) bool {
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get(name))) {
	case "true", "1", "yes", "on":
		return true
	}
	return false
}

// intVal reads a non-negative integer query param, 0 when absent/invalid.
func intVal(r *http.Request, name string) int {
	n, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get(name)))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// buildSearchQuery assembles the rawQuery string from q plus the structured filter
// params. It returns an error when no criterion is present, so a search always has
// at least one operator. min_faves accepts both min_likes and min_faves aliases.
func buildSearchQuery(r *http.Request) (string, error) {
	q := r.URL.Query()
	minLikes := intVal(r, "min_likes")
	if minLikes == 0 {
		minLikes = intVal(r, "min_faves")
	}
	f := xapi.SearchFilters{
		Query:            q.Get("q"),
		AllWords:         commaVals(r, "all_words"),
		AnyWords:         commaVals(r, "any_words"),
		ExactPhrases:     commaVals(r, "exact_phrases"),
		ExcludeWords:     commaVals(r, "exclude_words"),
		HashtagsAny:      commaVals(r, "hashtags"),
		HashtagsExclude:  commaVals(r, "exclude_hashtags"),
		FromUsers:        commaVals(r, "from"),
		ToUsers:          commaVals(r, "to"),
		MentioningUsers:  commaVals(r, "mention"),
		Lang:             q.Get("lang"),
		TweetType:        q.Get("tweet_type"),
		VerifiedOnly:     boolVal(r, "verified"),
		BlueVerifiedOnly: boolVal(r, "blue_verified"),
		HasImages:        boolVal(r, "has_images"),
		HasVideos:        boolVal(r, "has_videos"),
		HasLinks:         boolVal(r, "has_links"),
		HasMentions:      boolVal(r, "has_mentions"),
		HasHashtags:      boolVal(r, "has_hashtags"),
		MinLikes:         minLikes,
		MinReplies:       intVal(r, "min_replies"),
		MinRetweets:      intVal(r, "min_retweets"),
		Since:            q.Get("since"),
		Until:            q.Get("until"),
		Place:            q.Get("place"),
		Geocode:          q.Get("geocode"),
		Near:             q.Get("near"),
		Within:           q.Get("within"),
		List:             q.Get("list"),
		QuotedTweetID:    q.Get("quoted_tweet_id"),
		SinceID:          q.Get("since_id"),
		MaxID:            q.Get("max_id"),
	}
	built := xapi.BuildSearchQuery(f)
	if built == "" {
		return "", errNotFound
	}
	return built, nil
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	built, err := buildSearchQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "provide q or at least one search filter (from, since, min_faves, ...)")
		return
	}
	product, count, cursor := r.URL.Query().Get("product"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "SearchTimeline", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "SearchTimeline", searchRawVars(built, product), cursor, count)
		}
		return asRead(c.Search(built, product, count, cursor))
	})
}

// searchRawVars builds the SearchTimeline variables for the raw passthrough.
func searchRawVars(q, product string) map[string]any {
	if product == "" {
		product = "Latest"
	}
	return map[string]any{"rawQuery": q, "querySource": "typed_query", "product": product}
}

// searchPeople runs SearchTimeline with product=People, returning users.
func (s *Server) searchPeople(w http.ResponseWriter, r *http.Request) {
	built, err := buildSearchQuery(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "provide q or at least one search filter")
		return
	}
	count, cursor := countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "SearchTimeline", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "SearchTimeline", searchRawVars(built, "People"), cursor, count)
		}
		return asRead(c.SearchUsers(built, count, cursor))
	})
}

// tweetThread returns the author's self-thread a tweet belongs to. raw=true
// returns the TweetDetail page of the given id, not of the conversation root.
// It takes no ?sort: x.com marks the chain only in the default ranking.
func (s *Server) tweetThread(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "TweetDetail", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "TweetDetail", threadVars(id, xapi.SelfThreadRanking), "", 0)
		}
		ts, err := c.TweetThread(id)
		return ts, "", focalNotFound(err)
	})
}

// focalNotFound turns a *xapi.FocalError into the 404 of a missing focal tweet,
// with x.com's sentence when it withholds the tweet; other errors pass through.
func focalNotFound(err error) error {
	if fe, ok := errors.AsType[*xapi.FocalError](err); ok {
		return notFoundError{fe.Reason}
	}
	return err
}

// tweetReplies returns the direct replies to a tweet.
func (s *Server) tweetReplies(w http.ResponseWriter, r *http.Request) {
	id, mode := chi.URLParam(r, "id"), sortMode(r)
	s.serveRead(w, r, false, "TweetDetail", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "TweetDetail", threadVars(id, mode), "", 0)
		}
		ts, err := c.TweetReplies(id, mode)
		return ts, "", focalNotFound(err)
	})
}

// threadVars builds the TweetDetail raw-path variables, adding rankingMode when set.
func threadVars(id, mode string) map[string]any {
	v := map[string]any{"focalTweetId": id}
	if mode != "" {
		v["rankingMode"] = mode
	}
	return v
}

func (s *Server) listTweets(w http.ResponseWriter, r *http.Request) {
	id, count, cursor := chi.URLParam(r, "id"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "ListLatestTweetsTimeline", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "ListLatestTweetsTimeline", map[string]any{"listId": id}, cursor, count)
		}
		return asRead(c.ListTweets(id, count, cursor))
	})
}

func (s *Server) communityTweets(w http.ResponseWriter, r *http.Request) {
	id, count, cursor := chi.URLParam(r, "id"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "CommunityTweetsTimeline", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "CommunityTweetsTimeline", map[string]any{"communityId": id}, cursor, count)
		}
		return asRead(c.CommunityTweets(id, count, cursor))
	})
}

// spaceInfo returns the raw AudioSpaceById result (a Space's metadata, host,
// listeners). The {id} is the Space's base-encoded id, not a numeric id.
func (s *Server) spaceInfo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "AudioSpaceById", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "AudioSpaceById", map[string]any{"id": id}, "", 0)
		}
		sp, err := c.SpaceInfo(id)
		return sp, "", err
	})
}

// spaceStream returns a Space's live stream status (playback source, share url),
// resolved from the Space's media key. The {id} is the Space's base-encoded id.
func (s *Server) spaceStream(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "LiveVideoStreamStatus", func(c *xapi.XClient) (any, string, error) {
		st, err := c.SpaceStreamStatus(id)
		return st, "", err
	})
}

// tweetNotes returns every community note written on a tweet, including the
// proposals x.com has not displayed. A tweet's own community_note field carries
// only the displayed one.
func (s *Server) tweetNotes(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "BirdwatchFetchNotes", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "BirdwatchFetchNotes", map[string]any{"tweet_id": id}, "", 0)
		}
		n, err := c.TweetNotes(id)
		return n, "", err
	})
}

// broadcastInfo returns a live video Broadcast's metadata. Broadcasts are a
// separate surface from audio Spaces, so the {id} is a Broadcast id.
func (s *Server) broadcastInfo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "BroadcastQuery", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "BroadcastQuery", map[string]any{"id": id}, "", 0)
		}
		b, err := c.GetBroadcast(id)
		return b, "", err
	})
}

// broadcastStream returns a Broadcast's live stream status (playback source,
// share url), resolved from the Broadcast's media key.
func (s *Server) broadcastStream(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "LiveVideoStreamStatus", func(c *xapi.XClient) (any, string, error) {
		st, err := c.BroadcastStreamStatus(id)
		return st, "", err
	})
}

// communityMedia returns a community's media-only timeline.
func (s *Server) communityMedia(w http.ResponseWriter, r *http.Request) {
	id, count, cursor := chi.URLParam(r, "id"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "CommunityMediaTimeline", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "CommunityMediaTimeline", map[string]any{"communityId": id}, cursor, count)
		}
		return asRead(c.CommunityMedia(id, count, cursor))
	})
}

// communityHashtag returns a community's timeline filtered to one hashtag. The
// {tag} is sent without a leading '#'.
func (s *Server) communityHashtag(w http.ResponseWriter, r *http.Request) {
	id, tag := chi.URLParam(r, "id"), strings.TrimPrefix(chi.URLParam(r, "tag"), "#")
	count, cursor := countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "CommunityHashtagsTimeline", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			vars := map[string]any{"communityId": id, "hashtags": []string{tag}}
			return rawByVars(c, "CommunityHashtagsTimeline", vars, cursor, count)
		}
		return asRead(c.CommunityHashtags(id, tag, count, cursor))
	})
}

// bookmarkFolders returns the raw BookmarkFoldersSlice result (the account's
// bookmark folders). Account-scoped, so it needs a specific account.
func (s *Server) bookmarkFolders(w http.ResponseWriter, r *http.Request) {
	cursor := cursorParam(r)
	s.serveRead(w, r, true, "BookmarkFoldersSlice", func(c *xapi.XClient) (any, string, error) {
		return rawByVars(c, "BookmarkFoldersSlice", map[string]any{}, cursor, 0)
	})
}

// bookmarkFolderTweets returns the tweets in one bookmark folder. Account-scoped.
func (s *Server) bookmarkFolderTweets(w http.ResponseWriter, r *http.Request) {
	id, count, cursor := chi.URLParam(r, "id"), countParam(r), cursorParam(r)
	s.serveRead(w, r, true, "BookmarkFolderTimeline", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "BookmarkFolderTimeline", map[string]any{"bookmark_collection_id": id}, cursor, count)
		}
		return asRead(c.BookmarkFolderTweets(id, count, cursor))
	})
}

// bookmarks and home are account-scoped: they read the authenticated account's
// own timeline, so rotation is meaningless and a specific account is required.
func (s *Server) bookmarks(w http.ResponseWriter, r *http.Request) {
	count, cursor := countParam(r), cursorParam(r)
	s.serveRead(w, r, true, "Bookmarks", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, "Bookmarks", map[string]any{}, cursor, count)
		}
		return asRead(c.Bookmarks(count, cursor))
	})
}

// suggestions serves who-to-follow recommendations (account-scoped).
// ?creator_only=true limits them to creators.
func (s *Server) suggestions(w http.ResponseWriter, r *http.Request) {
	count, cursor := countParam(r), cursorParam(r)
	creatorOnly := r.URL.Query().Get("creator_only") == "true"
	s.serveRead(w, r, true, "ConnectTabTimeline", func(c *xapi.XClient) (any, string, error) {
		return asRead(c.Suggestions(creatorOnly, count, cursor))
	})
}

// ownLists serves the authenticated account's own lists (account-scoped).
func (s *Server) ownLists(w http.ResponseWriter, r *http.Request) {
	count, cursor := countParam(r), cursorParam(r)
	s.serveRead(w, r, true, "ListsManagementPageTimeline", func(c *xapi.XClient) (any, string, error) {
		return asRead(c.OwnLists(count, cursor))
	})
}

// userLists serves the lists a user owns.
func (s *Server) userLists(w http.ResponseWriter, r *http.Request) {
	handle, count, cursor := chi.URLParam(r, "handle"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "ListOwnerships", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawForUser(c, "ListOwnerships", handle, func(uid string) map[string]any {
				return map[string]any{"userId": uid, "isListMemberTargetUserId": uid}
			}, cursor, count)
		}
		return asRead(c.UserLists(handle, count, cursor))
	})
}

// userListMemberships serves the lists a user is a member of.
func (s *Server) userListMemberships(w http.ResponseWriter, r *http.Request) {
	handle, count, cursor := chi.URLParam(r, "handle"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "ListMemberships", func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return s.rawUID(c, "ListMemberships", handle, cursor, count)
		}
		return asRead(c.ListMemberships(handle, count, cursor))
	})
}

// analytics serves the account's analytics overview (account-scoped). The time
// window, granularity and metric set come from query params; the response shape
// varies per metric set, so it is returned raw.
func (s *Server) analytics(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	granularity, metrics := analyticsQuery(q)
	s.serveRead(w, r, true, "AccountOverviewQuery", func(c *xapi.XClient) (any, string, error) {
		out, err := c.Analytics(q.Get("from_time"), q.Get("to_time"), granularity, metrics, q.Get("verified_followers") == "true")
		return out, "", err
	})
}

// analyticsQuery reads ?granularity and ?metrics. x.com accepts the granularity
// values Daily and Weekly, so an empty one defaults to Daily; empty names in a
// comma list (metrics=a,,b) are dropped instead of sent as metric "".
func analyticsQuery(q url.Values) (granularity string, metrics []string) {
	granularity = q.Get("granularity")
	if granularity == "" {
		granularity = "Daily"
	}
	for m := range strings.SplitSeq(q.Get("metrics"), ",") {
		if m = strings.TrimSpace(m); m != "" {
			metrics = append(metrics, m)
		}
	}
	return granularity, metrics
}

// dmInbox serves the account's DM inbox (account-scoped). A cursor pages forward.
func (s *Server) dmInbox(w http.ResponseWriter, r *http.Request) {
	cursor := cursorParam(r)
	s.serveRead(w, r, true, "DMInboxInitial", func(c *xapi.XClient) (any, string, error) {
		inb, err := c.Inbox(cursor)
		return inb, "", err
	})
}

// dmConversation serves one DM conversation's messages (account-scoped).
func (s *Server) dmConversation(w http.ResponseWriter, r *http.Request) {
	id, cursor := chi.URLParam(r, "id"), cursorParam(r)
	s.serveRead(w, r, true, "DMConversation", func(c *xapi.XClient) (any, string, error) {
		conv, err := c.Conversation(id, cursor)
		return conv, "", err
	})
}

// jobSearch searches X Jobs from structured query params.
func (s *Server) jobSearch(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := xapi.JobSearchFilter{
		Keyword:        q.Get("keyword"),
		LocationID:     q.Get("location_id"),
		Location:       q.Get("location"),
		LocationType:   q.Get("location_type"),
		SeniorityLevel: q.Get("seniority"),
		CompanyName:    q.Get("company"),
		EmploymentType: q.Get("employment_type"),
		Industry:       q.Get("industry"),
	}
	count, cursor := countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "JobSearchQueryScreenJobsQuery", func(c *xapi.XClient) (any, string, error) {
		return asRead(c.JobSearch(f, count, cursor))
	})
}

// jobDetails returns one job by id.
func (s *Server) jobDetails(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	s.serveRead(w, r, false, "JobScreenQuery", func(c *xapi.XClient) (any, string, error) {
		j, err := c.JobDetails(id)
		return j, "", err
	})
}

// jobLocations returns location suggestions for a query.
func (s *Server) jobLocations(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query().Get("query")
	s.serveRead(w, r, false, "LocationSelectorQuery", func(c *xapi.XClient) (any, string, error) {
		locs, err := c.JobLocations(query)
		return locs, "", err
	})
}

// home serves the ranked home timeline, or the chronological one with
// ?chronological=true (aka ?latest=true).
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	count, cursor := countParam(r), cursorParam(r)
	q := r.URL.Query()
	latest := q.Get("chronological") == "true" || q.Get("latest") == "true"
	op := "HomeTimeline"
	if latest {
		op = "HomeLatestTimeline"
	}
	s.serveRead(w, r, true, op, func(c *xapi.XClient) (any, string, error) {
		if rawParam(r) {
			return rawByVars(c, op, map[string]any{}, cursor, count)
		}
		if latest {
			return asRead(c.HomeLatest(count, cursor))
		}
		return asRead(c.Home(count, cursor))
	})
}
