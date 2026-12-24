package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/logging"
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

// asRead adapts a typed (items, cursor, err) list result into the readFn shape.
func asRead[T any](items []T, cursor string, err error) (any, string, error) {
	return items, cursor, err
}

// errOtherAccount signals a bound key naming an account it is not bound to -> 403.
var errOtherAccount = errors.New("the API key is bound to another account")

// errUnknownAccount signals an X-Account that names no stored account -> 400.
var errUnknownAccount = errors.New("no account has the label in X-Account")

// errAccountDisabled signals a request for an account that is turned off, by the
// operator or after a ban -> 403.
var errAccountDisabled = errors.New("the account is disabled")

// pickAccount selects the account for a request: the one the request names, or,
// for a read that names none and is not account-scoped, the next one in the pool
// for ops, so an account cooling down on one of them is skipped while it still
// serves other ops. An account that is turned off is errAccountDisabled.
func (s *Server) pickAccount(r *http.Request, scoped bool, ops ...string) (store.Account, bool, error) {
	label := strings.TrimSpace(r.Header.Get("X-Account"))
	if label == "" && !scoped {
		a, err := s.pool.Next(r.Context(), ops...)
		return a, false, err
	}
	a, err := s.namedAccount(r, label)
	if err == nil && !a.Enabled {
		return store.Account{}, true, errAccountDisabled
	}
	return a, true, err
}

// namedAccount returns the account a request names: the one with this X-Account
// label, else errUnknownAccount, or the key's bound account, else errNeedAccount.
// A key bound to an account may name only that one.
func (s *Server) namedAccount(r *http.Request, label string) (store.Account, error) {
	if ri := getReqInfo(r); ri != nil && ri.apiKey != nil && ri.apiKey.BoundAccountID != nil {
		return s.boundAccount(*ri.apiKey.BoundAccountID, label)
	}
	if label == "" {
		return store.Account{}, errNeedAccount
	}
	a, err := s.store.GetAccountByLabel(label)
	if errors.Is(err, sql.ErrNoRows) {
		err = errUnknownAccount
	}
	return a, err
}

// boundAccount returns the account a key is bound to, or errOtherAccount when
// label names another one. It never looks label up, so the caller cannot find
// out which accounts exist.
func (s *Server) boundAccount(id int64, label string) (store.Account, error) {
	a, err := s.store.GetAccount(id)
	if err != nil {
		return store.Account{}, err
	}
	if label != "" && label != a.Label {
		return store.Account{}, errOtherAccount
	}
	return a, nil
}

// readFn runs one read against a client and returns the payload plus the next
// pagination cursor ("" when there is none or the endpoint is not paginated).
type readFn func(*xapi.XClient) (any, string, error)

// blockedAccounts serves GET /v1/me/blocks: the account's blocked users
// (account-scoped, BlockedAccountsAll).
func (s *Server) blockedAccounts(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, true, "BlockedAccountsAll", func(c *xapi.XClient) (any, string, error) {
		return asRead(c.BlockedAccounts(countParam(r), cursorParam(r)))
	})
}

// mutedAccounts serves GET /v1/me/mutes: the account's muted users
// (account-scoped, MutedAccounts).
func (s *Server) mutedAccounts(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, true, "MutedAccounts", func(c *xapi.XClient) (any, string, error) {
		return asRead(c.MutedAccounts(countParam(r), cursorParam(r)))
	})
}

// followRequests serves GET /v1/me/follow-requests/incoming and /outgoing: one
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
		if wantsRaw(r) {
			return s.rawUID(c, "FollowersYouKnow", handle, cursor, count)
		}
		return asRead(c.FollowersYouKnow(handle, count, cursor))
	})
}

// myArticles serves GET /v1/me/articles (lifecycle Published) and
// /v1/me/articles/drafts (Draft): the account's own long-form Articles. x.com's
// ArticleEntitiesSlice returns only the signed-in account's own Articles, so
// the user id comes from the account itself (Viewer) and the read is
// account-scoped.
func (s *Server) myArticles(lifecycle string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		count, cursor := countParam(r), cursorParam(r)
		s.serveRead(w, r, true, "ArticleEntitiesSlice", func(c *xapi.XClient) (any, string, error) {
			me, err := c.Me()
			if err != nil {
				return nil, "", err
			}
			if me.RestID == "" {
				return nil, "", errors.New("x.com's Viewer reply carries no user id")
			}
			if wantsRaw(r) {
				return rawByVars(c, "ArticleEntitiesSlice", map[string]any{"userId": me.RestID, "lifecycle": lifecycle}, cursor, count)
			}
			return asRead(c.UserArticles(me.RestID, lifecycle, count, cursor))
		})
	}
}

// hashflags serves GET /v1/hashflags: the active hashflag emojis (hashmojis).
// It is not account-scoped, because the list is global.
func (s *Server) hashflags(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "Hashflags", func(c *xapi.XClient) (any, string, error) {
		hf, err := c.Hashflags()
		return asRead(hf, "", err)
	})
}

// liveSpaces serves GET /v1/me/spaces/live: currently-live Spaces from the account's
// network (account-scoped, Fleetline).
func (s *Server) liveSpaces(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, true, "Fleetline", func(c *xapi.XClient) (any, string, error) {
		sp, err := c.LiveSpaces()
		return asRead(sp, "", err)
	})
}

// sidebarTrends serves GET /v1/trends/sidebar: the personalized "What's
// happening" trends (ExploreSidebar). The raw media type returns the upstream payload.
func (s *Server) sidebarTrends(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "ExploreSidebar", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "ExploreSidebar", map[string]any{}, "", 0)
		}
		tr, err := c.SidebarTrends()
		return asRead(tr, "", err)
	})
}

// explore serves GET /v1/explore: the trends on the personalized Explore "For
// You" page (ExplorePage), including AI "Today's News" stories. The raw media type returns
// the full upstream page (tweets and users included) and paginates.
func (s *Server) explore(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "ExplorePage", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "ExplorePage", map[string]any{}, cursorParam(r), countParam(r))
		}
		tr, err := c.ExploreTrends()
		return asRead(tr, "", err)
	})
}

// accountAnalytics serves POST /v1/me/analytics/overview: the authenticated
// account's analytics overview (account-scoped, accountOverviewDailyQuery).
// The body's from and to bound the current window (RFC3339 or unix-ms; default
// the last 28 days). The raw media type returns the upstream payload with its
// full daily series.
func (s *Server) accountAnalytics(w http.ResponseWriter, r *http.Request) {
	var b overviewBody
	if !readQuery(w, r, &b) {
		return
	}
	from, to, err := b.window(time.Now())
	if refuse(w, err) {
		return
	}
	s.serveRead(w, r, true, "accountOverviewDailyQuery", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "accountOverviewDailyQuery", xapi.AnalyticsVars(from, to), "", 0)
		}
		a, err := c.AccountAnalytics(from, to)
		return a, "", err
	})
}

// hiddenReplies serves GET /v1/tweets/{tweetId}/hidden: the hidden replies under the
// account's tweet (account-scoped, ModeratedTimeline).
func (s *Server) hiddenReplies(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "tweetId")
	s.serveRead(w, r, true, "ModeratedTimeline", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "ModeratedTimeline", map[string]any{"rootTweetId": id}, cursorParam(r), countParam(r))
		}
		return asRead(c.ModeratedReplies(id, countParam(r), cursorParam(r)))
	})
}

// tweetQuotes serves GET /v1/tweets/{tweetId}/quotes: tweets quoting the given tweet,
// via the quoted_tweet_id: search operator (no dedicated op exists).
func (s *Server) tweetQuotes(w http.ResponseWriter, r *http.Request) {
	query := "quoted_tweet_id:" + chi.URLParam(r, "tweetId")
	s.serveRead(w, r, false, "SearchTimeline", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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
		if wantsRaw(r) {
			return rawByVars(c, "SearchTimeline", searchRawVars("@"+u.ScreenName, "Latest"), cursorParam(r), countParam(r))
		}
		return asRead(c.Search("@"+u.ScreenName, "Latest", countParam(r), cursorParam(r)))
	}, profileOp(handle))
}

// accountMe serves GET /v1/me: the authenticated account's own profile
// (account-scoped, Viewer).
func (s *Server) accountMe(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, true, "Viewer", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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
// endpoint's primary GraphQL op, used for per-op account selection and locking;
// also names the ops the read sends besides it, such as a handle lookup, so
// rotation skips an account that rests on one of those too.
func (s *Server) serveRead(w http.ResponseWriter, r *http.Request, scoped bool, op string, do readFn, also ...string) {
	s.serveReadPub(w, r, scoped, op, do, nil, also...)
}

// serveReadPub is serveRead with an optional public no-auth fallback (pub), used
// when the account pool is exhausted or an authed read is rejected (401/403) and
// the operator enabled it. pub is nil for endpoints FxTwitter cannot serve.
func (s *Server) serveReadPub(w http.ResponseWriter, r *http.Request, scoped bool, op string, do readFn, pub func() (any, error), also ...string) {
	a := s.rotateRead(r, scoped, op, do, also...)
	if a.outcome == outcomeDone {
		writeResult(w, r, a.payload, a.cursor)
		return
	}
	s.failRead(w, r, a, pub)
}

// readAttempt is what one try of a read gave: the payload and next cursor when
// outcome is outcomeDone, else err.
type readAttempt struct {
	payload any
	cursor  string
	err     error
	outcome readOutcome
}

// rotateRead runs a read, moving to another account for as long as the outcome
// asks for one, at most maxReadAttempts times. It writes no response.
func (s *Server) rotateRead(r *http.Request, scoped bool, op string, do readFn, also ...string) readAttempt {
	ops := append([]string{op}, also...)
	var a readAttempt
	for range maxReadAttempts {
		if a = s.attemptRead(r, scoped, ops, do); a.outcome != outcomeRetry {
			return a
		}
	}
	s.setPoolWait(r.Context(), asUpstream(a.err), ops)
	return a
}

// setPoolWait makes the wait of a rotating read's last refusal the pool's: a
// repeat goes to whichever account is free first for every op of the read, not to
// the one that refused.
func (s *Server) setPoolWait(ctx context.Context, up *xapi.UpstreamError, ops []string) {
	if up == nil || upstreamStatus(up) != http.StatusTooManyRequests {
		return
	}
	wait, err := s.pool.Wait(append(ops, lockOp(ops[0], up))...)
	if err != nil {
		logging.Errorf(ctx, "server: wait for an account on %s: %v", ops[0], err)
	}
	up.RetryAfter = wait
}

// attemptRead runs a read once, on the account pickAccount gives, and applies
// what the reply means for that account. ops starts with the read's primary op.
// It writes no response. The read ends when the caller closes the connection or
// the server stops; that says nothing about the account, so it has no effect on
// it.
func (s *Server) attemptRead(r *http.Request, scoped bool, ops []string, do readFn) readAttempt {
	if err := context.Cause(r.Context()); err != nil {
		return readAttempt{err: err, outcome: outcomeFail}
	}
	acct, pinned, err := s.pickAccount(r, scoped, ops...)
	if err == nil && pinned {
		err = s.pool.Use(r.Context(), acct.ID)
	}
	if err != nil {
		return readAttempt{err: err, outcome: outcomeNoAccount}
	}
	setAccount(r, acct.ID)
	cli := xapi.NewClientFor(s.sess, toXAPI(acct)).WithContext(r.Context())
	payload, cur, err := do(cli)
	s.observe(r.Context(), acct.ID, cli)
	if ended := context.Cause(r.Context()); ended != nil && err != nil && asUpstream(err) == nil {
		return readAttempt{err: ended, outcome: outcomeFail}
	}
	if err != nil {
		return readAttempt{err: err, outcome: s.failedOutcome(r.Context(), err, acct.ID, ops[0], pinned, cli.RateLimits())}
	}
	return readAttempt{payload: payload, cursor: cur, outcome: outcomeDone}
}

// observe applies the rate-limit headers of every reply cli got to the op that
// got it. A request can send several ops, such as a handle lookup before a
// timeline, and x.com limits each by itself.
func (s *Server) observe(ctx context.Context, accountID int64, cli *xapi.XClient) {
	for op, rl := range cli.RateLimits() {
		s.pool.Observe(ctx, accountID, op, rl)
	}
}

// failedOutcome applies the account side effects of a read error and returns
// how the read goes on. limits holds the rate limit of each op the read sent.
func (s *Server) failedOutcome(ctx context.Context, err error, accountID int64, op string, pinned bool, limits map[string]*xapi.RateLimit) readOutcome {
	s.metrics.upstreamError(op, err)
	if errors.Is(err, errNotFound) {
		return outcomeFail
	}
	if up := asUpstream(err); up != nil {
		return s.applyUpstreamEffect(ctx, up, accountID, op, pinned, limits[lockOp(op, up)])
	}
	if s.rotateOnTransport(ctx, err, accountID, op, pinned) {
		return outcomeRetry
	}
	return outcomeFail
}

// failRead answers a read that did not succeed: from the public fallback when
// no account was left to try or x.com refused the read (401/403), else with the
// error.
func (s *Server) failRead(w http.ResponseWriter, r *http.Request, a readAttempt, pub func() (any, error)) {
	switch {
	case a.outcome == outcomeNoAccount:
		s.readWithoutAccount(w, r, a.err, pub)
	case errors.Is(a.err, errNotFound):
		recordErr(r, a.err)
		writeError(w, http.StatusNotFound, notFoundText(a.err))
	case a.outcome == outcomeHTMLBlock:
		recordErr(r, a.err)
		writeError(w, http.StatusBadGateway, "upstream returned an anti-bot/HTML block; try again later")
	case (a.outcome == outcomeRetry || isRefusal(a.err)) && s.tryPublic(w, r, pub):
	default:
		fail(w, r, a.err)
	}
}

// isRefusal reports whether x.com refused the read with a 401 or 403.
func isRefusal(err error) bool {
	up := asUpstream(err)
	return up != nil && (up.Status == http.StatusUnauthorized || up.Status == http.StatusForbidden)
}

// rotateOnTransport reports whether a read should move to the next account
// because x.com could not be reached through this one (a dead proxy or
// network), and then locks the account on op. A pinned read names its account,
// so it gets the error instead.
func (s *Server) rotateOnTransport(ctx context.Context, err error, id int64, op string, pinned bool) bool {
	if _, ok := errors.AsType[*xapi.TransportError](err); !ok || pinned {
		return false
	}
	s.pool.FailTransport(ctx, id, op)
	return true
}

// rawUID serves the raw media type passthrough for a userId-keyed op: it resolves the
// handle to an id, then returns the unparsed GQL page.
func (s *Server) rawUID(c *xapi.XClient, op, handle, cursor string, count int) (any, string, error) {
	return rawForUser(c, op, handle, func(uid string) map[string]any {
		return map[string]any{"userId": uid}
	}, cursor, count)
}

// rawForUser serves the raw media type passthrough for an op keyed by a user id: it
// resolves the handle to an id, then returns the unparsed GQL page for the
// variables vars builds from that id.
func rawForUser(c *xapi.XClient, op, handle string, vars func(uid string) map[string]any, cursor string, count int) (any, string, error) {
	uid, err := c.ResolveUID(handle)
	if err != nil {
		return nil, "", err
	}
	return rawByVars(c, op, vars(uid), cursor, count)
}

// rawByVars serves the raw media type passthrough for an op with fixed variables. A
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
	case isBanned(up):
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
// the account must be disabled rather than merely cooled down. Code 88 is never
// a ban, even while the 15-minute budget is not used up: x.com also has a 24-hour
// limit that no header shows, and the account works again after it.
func isBanned(up *xapi.UpstreamError) bool {
	return up.Code == 32 || up.Code == 326 || up.Code == codeSuspended ||
		(up.Status == 403 && up.Msg == "OK")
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

// markAccountUsed counts a cookie test of the panel, which the daily cap never
// refuses. The answer is already decided, so a failed write is logged instead of
// failing it; otherwise the cap would undercount without a trace.
func (s *Server) markAccountUsed(ctx context.Context, id int64) {
	if _, err := s.store.UseAccount(id, 0); err != nil {
		logging.Errorf(ctx, "server: mark account %d used: %v", id, err)
	}
}

// markAPIKeyUsed records the key's last use; a failed write is logged and the
// request goes on, because the key itself was valid.
func (s *Server) markAPIKeyUsed(ctx context.Context, id int64) {
	if err := s.store.MarkAPIKeyUsed(id); err != nil {
		logging.Errorf(ctx, "server: mark API key %d used: %v", id, err)
	}
}

// disableBanned turns off an account x.com refused. The upstream call has already
// run, so a failed store write must not change the response; it is logged, because
// otherwise a banned account stays enabled with no trace.
func (s *Server) disableBanned(ctx context.Context, id int64, up *xapi.UpstreamError) {
	if err := s.store.DisableAccount(id, banReason(up)); err != nil {
		logging.Errorf(ctx, "server: disable banned account %d: %v", id, err)
	}
}

// readOutcome is how one try of a read ended, after its pool and account side
// effects have been applied.
type readOutcome int

const (
	outcomeRetry     readOutcome = iota // rotate to another account
	outcomeFail                         // write the error
	outcomeHTMLBlock                    // write a 502 anti-bot/HTML block
	outcomeNoAccount                    // no account could be picked
	outcomeDone                         // the read succeeded
)

// applyUpstreamEffect performs the pool/account side effects for an upstream error
// (disable a banned account, cool a rate-limited op, refresh stale features) and
// returns how the caller should finish: retry to rotate, fail to write the error,
// or a dedicated HTML-block response. It writes no response; failRead renders
// the body.
func (s *Server) applyUpstreamEffect(ctx context.Context, up *xapi.UpstreamError, accountID int64, op string, pinned bool, rl *xapi.RateLimit) readOutcome {
	switch classifyUpstream(up, rl) {
	case kindBan:
		s.disableBanned(ctx, accountID, up)
		if !pinned {
			return outcomeRetry
		}
	case kindRateLimit:
		if !pinned {
			s.pool.Fail(ctx, accountID, lockOp(op, up), rlStatus(up))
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

// tryPublic runs the public fallback when enabled; returns true if it answered.
func (s *Server) tryPublic(w http.ResponseWriter, r *http.Request, pub func() (any, error)) bool {
	// The public tiers give the parsed model only, never x.com's raw reply.
	if pub == nil || wantsRaw(r) || !s.store.GetSettingBool(store.SettingPublicFallback, false) {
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

// readWithoutAccount answers a read no account could be picked for: from the
// public fallback when the pool is exhausted, else with the error. A request
// that named an account it cannot have gets the refusal, never public data.
func (s *Server) readWithoutAccount(w http.ResponseWriter, r *http.Request, err error, pub func() (any, error)) {
	if _, exhausted := errors.AsType[*noAccountError](err); exhausted && s.tryPublic(w, r, pub) {
		return
	}
	s.failPick(w, r, err)
}

// failPick maps an account-selection error to a status. An error of the database
// is logged, because its text says nothing to the caller.
func (s *Server) failPick(w http.ResponseWriter, r *http.Request, err error) {
	recordErr(r, err)
	none, exhausted := errors.AsType[*noAccountError](err)
	switch {
	case errors.Is(err, errNeedAccount):
		writeErrorCode(w, http.StatusBadRequest, codeAccountRequired, "this endpoint needs a specific account: send X-Account or bind the API key to an account")
	case errors.Is(err, errUnknownAccount):
		writeErrorCode(w, http.StatusBadRequest, codeUnknownAccount, "no account has the label in X-Account: send the x.com handle of a stored account, without the @")
	case errors.Is(err, errOtherAccount):
		writeErrorCode(w, http.StatusForbidden, codeOtherAccount, "this API key is bound to another account: leave out X-Account or name the bound account")
	case errors.Is(err, errAccountDisabled):
		writeErrorCode(w, http.StatusForbidden, codeAccountDisabled, "the account is disabled: check it in the admin panel and enable it")
	case errors.Is(err, errDailyLimit):
		now := time.Now()
		setRetryAfter(w, dayEnd(now).Sub(now))
		writeErrorCode(w, http.StatusTooManyRequests, codeDailyLimit, "the account is at its daily request cap: it reads again after midnight UTC")
	case exhausted:
		setRetryAfter(w, none.wait)
		writeErrorCode(w, http.StatusServiceUnavailable, codeNoAccount, none.Error())
	default:
		logging.Errorf(r.Context(), "server: pick an account: %v", err)
		writeError(w, http.StatusServiceUnavailable, "the server could not read its accounts; try again later")
	}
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
	s.serveReadPub(w, r, false, profileOp(handle), func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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
		s.metrics.upstreamError("SyndicationProfile", err)
		fail(w, r, err)
		return
	}
	writeResult(w, r, tweets, "")
}

// rawUserResult serves the raw media type profile passthrough, choosing UserByRestId
// for a numeric handle and UserByScreenName otherwise.
func rawUserResult(c *xapi.XClient, handle string) (any, string, error) {
	if allDigits(handle) {
		return rawByVars(c, "UserByRestId", map[string]any{"userId": handle}, "", 1)
	}
	return rawByVars(c, "UserByScreenName", map[string]any{"screen_name": handle}, "", 1)
}

// profileOp is the op lookupUser and rawUserResult send for handle, so rotation
// checks the lock of the op x.com counts.
func profileOp(handle string) string {
	if allDigits(handle) {
		return "UserByRestId"
	}
	return "UserByScreenName"
}

// handleLookup is the op a read keyed by a user id sends first to turn a handle
// into that id (ResolveUID); a numeric id needs none.
func handleLookup(handle string) []string {
	if allDigits(handle) {
		return nil
	}
	return []string{"UserByScreenName"}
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

// readTweets adapts a handle-keyed tweet-list client method into a read handler.
// op is the primary GraphQL op, threaded through for per-op account selection and
// locking. The endpoints support X-Cursor (manual paging) and the raw media type.
func (s *Server) readTweets(param, op string, fn func(*xapi.XClient, string, int, string) ([]xapi.Tweet, string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		arg, count, cursor := chi.URLParam(r, param), countParam(r), cursorParam(r)
		s.serveRead(w, r, false, op, func(c *xapi.XClient) (any, string, error) {
			if wantsRaw(r) {
				return s.rawUID(c, op, arg, cursor, count)
			}
			return asRead(fn(c, arg, count, cursor))
		}, handleLookup(arg)...)
	}
}

// readUsers adapts a handle-keyed user-list client method into a read handler.
func (s *Server) readUsers(param, op string, fn func(*xapi.XClient, string, int, string) ([]xapi.XUser, string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		arg, count, cursor := chi.URLParam(r, param), countParam(r), cursorParam(r)
		s.serveRead(w, r, false, op, func(c *xapi.XClient) (any, string, error) {
			if wantsRaw(r) {
				return s.rawUID(c, op, arg, cursor, count)
			}
			return asRead(fn(c, arg, count, cursor))
		}, handleLookup(arg)...)
	}
}

// readUsersID adapts an id-keyed user-list client method (list members, community
// members/moderators) into a read handler. varKey is the GraphQL variable name for
// the raw path, because these ops key on listId/communityId, not a resolved userId.
func (s *Server) readUsersID(param, op, varKey string, fn func(*xapi.XClient, string, int, string) ([]xapi.XUser, string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		arg, count, cursor := chi.URLParam(r, param), countParam(r), cursorParam(r)
		s.serveRead(w, r, false, op, func(c *xapi.XClient) (any, string, error) {
			if wantsRaw(r) {
				return rawByVars(c, op, map[string]any{varKey: arg}, cursor, count)
			}
			return asRead(fn(c, arg, count, cursor))
		})
	}
}

// userAbout returns the flat AboutAccountQuery result (account origin, username
// history, identity verification). The raw media type returns the unparsed GraphQL.
func (s *Server) userAbout(w http.ResponseWriter, r *http.Request) {
	handle := strings.TrimPrefix(chi.URLParam(r, "handle"), "@")
	s.serveRead(w, r, false, "AboutAccountQuery", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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
	}, handleLookup(handle)...)
}

// userOriginals serves a user's own posts without reposts: newest first on
// /posts-only, x.com's most-liked order on /posts-only/popular.
func (s *Server) userOriginals(popular bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		handle, count, cursor := chi.URLParam(r, "handle"), countParam(r), cursorParam(r)
		s.serveRead(w, r, false, "UserOriginalsTimeline", func(c *xapi.XClient) (any, string, error) {
			if wantsRaw(r) {
				return rawForUser(c, "UserOriginalsTimeline", handle, func(uid string) map[string]any {
					return xapi.OriginalsVars(uid, popular)
				}, cursor, count)
			}
			return asRead(c.UserOriginals(handle, popular, count, cursor))
		}, handleLookup(handle)...)
	}
}

// listBySlug serves GET /v1/users/{handle}/lists/{slug}: a list's metadata by
// its owner's handle and its slug.
func (s *Server) listBySlug(w http.ResponseWriter, r *http.Request) {
	owner := chi.URLParam(r, "handle")
	slug, err := pathText(r, "slug")
	if err != nil {
		fail(w, r, err)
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
	id := chi.URLParam(r, "listId")
	s.serveRead(w, r, false, "ListByRestId", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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
	id := chi.URLParam(r, "communityId")
	s.serveRead(w, r, false, "CommunityByRestId", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "CommunityByRestId", map[string]any{"communityId": id}, "", 0)
		}
		cm, err := c.CommunityInfo(id)
		if err == nil && cm == nil {
			return nil, "", errNotFound
		}
		return cm, "", err
	})
}

// searchCommunities serves the raw community search for the body's q. An empty
// keyword is refused here instead of spending an upstream call.
func (s *Server) searchCommunities(w http.ResponseWriter, r *http.Request) {
	q, ok := keyword(w, r)
	if !ok {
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
	var b communityPostSearchBody
	if !readQuery(w, r, &b) {
		return
	}
	q := strings.TrimSpace(b.Q)
	if q == "" {
		writeError(w, http.StatusBadRequest, "q is required")
		return
	}
	product := b.Product
	op, ok := xapi.CommunityPostSearchOp(product)
	if !ok {
		writeError(w, http.StatusBadRequest, "product must be Top or Latest")
		return
	}
	count, cursor := countParam(r), cursorParam(r)
	s.serveRead(w, r, false, op, func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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

// trends returns the raw GenericTimelineById result for the trending category
// on /v1/trends, or for {category} on /v1/trends/categories/{category}. An
// unknown category is passed through as a literal timeline id.
func (s *Server) trends(w http.ResponseWriter, r *http.Request) {
	cat, err := pathText(r, "category")
	if err != nil {
		fail(w, r, err)
		return
	}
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
	id := chi.URLParam(r, "tweetId")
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
		if wantsRaw(r) {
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
	id := chi.URLParam(r, "tweetId")
	pub := func() (any, error) { return s.sess.PublicTweet(id) }
	s.serveReadPub(w, r, false, "TweetResultByRestId", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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
	id, count, cursor := chi.URLParam(r, "tweetId"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "Retweeters", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "Retweeters", map[string]any{"tweetId": id}, cursor, count)
		}
		return asRead(c.Retweeters(id, count, cursor))
	})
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

// numericID answers 400 before any account is picked when the path value named
// param is not a numeric id. x.com answers such an id with no data, which a read
// would otherwise pass on as an empty 200 or a 502.
func numericID(param string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if id := chi.URLParam(r, param); !validID(id) {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("%s must be a numeric id; %q is not one", param, id))
			return
		}
		h(w, r)
	}
}

// userID returns just the id<->username mapping for one user (handle or numeric).
func (s *Server) userID(w http.ResponseWriter, r *http.Request) {
	handle := chi.URLParam(r, "handle")
	s.serveRead(w, r, false, profileOp(handle), func(c *xapi.XClient) (any, string, error) {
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

// usersResolve maps many users to {id, username}. ids resolves numeric ids to
// usernames (one UsersByRestIds call); handles resolves @handles to ids (one
// UsersByScreenNames call).
func (s *Server) usersResolve(w http.ResponseWriter, r *http.Request) {
	ids, handles, ok := eitherUsers(w, r)
	if !ok {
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

// usersByIDs looks up many profiles in one call. ids uses UsersByRestIds;
// handles uses UsersByScreenNames.
func (s *Server) usersByIDs(w http.ResponseWriter, r *http.Request) {
	ids, handles, ok := eitherUsers(w, r)
	if !ok {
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
		if wantsRaw(r) {
			return rawByVars(c, "UsersByRestIds", map[string]any{"userIds": ids}, "", 0)
		}
		u, err := c.UsersByIDs(ids)
		return u, "", err
	})
}

// tweetsByIDs looks up many tweets in one call (TweetResultsByRestIds).
func (s *Server) tweetsByIDs(w http.ResponseWriter, r *http.Request) {
	var b tweetLookupBody
	if !readQuery(w, r, &b) {
		return
	}
	ids := trimmed(b.IDs)
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "ids is required")
		return
	}
	if refuse(w, checkIDs(ids)) {
		return
	}
	s.serveRead(w, r, false, "TweetResultsByRestIds", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "TweetResultsByRestIds", map[string]any{"tweetIds": ids}, "", 0)
		}
		tw, err := c.TweetsByIDs(ids)
		return tw, "", err
	})
}

// getLikers returns the users who liked a tweet (Favoriters).
func (s *Server) getLikers(w http.ResponseWriter, r *http.Request) {
	id, count, cursor := chi.URLParam(r, "tweetId"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "Favoriters", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "Favoriters", map[string]any{"tweetId": id}, cursor, count)
		}
		return asRead(c.Favoriters(id, count, cursor))
	})
}

// tweetHistory returns the raw TweetEditHistory result (edit versions). Served raw
// because the edit-history shape is not the standard timeline.
func (s *Server) tweetHistory(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "tweetId")
	s.serveRead(w, r, false, "TweetEditHistory", func(c *xapi.XClient) (any, string, error) {
		return rawByVars(c, "TweetEditHistory", map[string]any{"tweetId": id}, "", 0)
	})
}

// translationID returns the {tweetId} of a translation route, writing a 400 when it
// is not numeric: the id becomes part of the upstream URL path.
func translationID(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "tweetId")
	if !allDigits(id) {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("tweetId must be a numeric id; %q is not one", id))
		return "", false
	}
	return id, true
}

// tweetTranslation serves /v1/tweets/{tweetId}/translation and /translation/{lang}:
// the web client's "Translate post" translation (Google), English when {lang}
// is absent. The lang becomes part of the upstream URL path too, so one that is
// not a language code is a 400 before any account is used.
func (s *Server) tweetTranslation(w http.ResponseWriter, r *http.Request) {
	id, ok := translationID(w, r)
	if !ok {
		return
	}
	lang := pathLang(r)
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

// search runs a tweet search from the filters of a tweetSearchBody.
func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	var b tweetSearchBody
	if !readQuery(w, r, &b) {
		return
	}
	built, err := b.query()
	if refuse(w, err) {
		return
	}
	product, count, cursor := b.Product, countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "SearchTimeline", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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
	var b searchFilterBody
	if !readQuery(w, r, &b) {
		return
	}
	built, err := b.query()
	if refuse(w, err) {
		return
	}
	count, cursor := countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "SearchTimeline", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "SearchTimeline", searchRawVars(built, "People"), cursor, count)
		}
		return asRead(c.SearchUsers(built, count, cursor))
	})
}

// tweetThread returns the author's self-thread a tweet belongs to. The raw media type
// returns the TweetDetail page of the given id, not of the conversation root.
// It takes no ?sort: x.com marks the chain only in the default ranking.
func (s *Server) tweetThread(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "tweetId")
	s.serveRead(w, r, false, "TweetDetail", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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

// tweetReplies returns the direct replies to a tweet, ranked by x.com's
// default on /replies or by {sort} on /replies/{sort}.
func (s *Server) tweetReplies(w http.ResponseWriter, r *http.Request) {
	mode, ok := replyRanking(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "sort must be relevance, recency or likes")
		return
	}
	id := chi.URLParam(r, "tweetId")
	s.serveRead(w, r, false, "TweetDetail", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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
	id, count, cursor := chi.URLParam(r, "listId"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "ListLatestTweetsTimeline", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "ListLatestTweetsTimeline", map[string]any{"listId": id}, cursor, count)
		}
		return asRead(c.ListTweets(id, count, cursor))
	})
}

func (s *Server) communityTweets(w http.ResponseWriter, r *http.Request) {
	id, count, cursor := chi.URLParam(r, "communityId"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "CommunityTweetsTimeline", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "CommunityTweetsTimeline", map[string]any{"communityId": id}, cursor, count)
		}
		return asRead(c.CommunityTweets(id, count, cursor))
	})
}

// spaceInfo returns the raw AudioSpaceById result (a Space's metadata, host,
// listeners). The {spaceId} is the Space's base-encoded id, not a numeric id.
func (s *Server) spaceInfo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "spaceId")
	s.serveRead(w, r, false, "AudioSpaceById", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "AudioSpaceById", map[string]any{"id": id}, "", 0)
		}
		sp, err := c.SpaceInfo(id)
		return sp, "", err
	})
}

// spaceStream returns a Space's live stream status (playback source, share url),
// resolved from the Space's media key. The {spaceId} is the Space's base-encoded id.
func (s *Server) spaceStream(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "spaceId")
	s.serveRead(w, r, false, "LiveVideoStreamStatus", func(c *xapi.XClient) (any, string, error) {
		st, err := c.SpaceStreamStatus(id)
		return st, "", err
	})
}

// tweetNotes returns every community note written on a tweet, including the
// proposals x.com has not displayed. A tweet's own community_note field carries
// only the displayed one.
func (s *Server) tweetNotes(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "tweetId")
	s.serveRead(w, r, false, "BirdwatchFetchNotes", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "BirdwatchFetchNotes", map[string]any{"tweet_id": id}, "", 0)
		}
		n, err := c.TweetNotes(id)
		return n, "", err
	})
}

// broadcastInfo returns a live video Broadcast's metadata. Broadcasts are a
// separate surface from audio Spaces, so the {broadcastId} is a Broadcast id.
func (s *Server) broadcastInfo(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "broadcastId")
	s.serveRead(w, r, false, "BroadcastQuery", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "BroadcastQuery", map[string]any{"id": id}, "", 0)
		}
		b, err := c.GetBroadcast(id)
		return b, "", err
	})
}

// broadcastStream returns a Broadcast's live stream status (playback source,
// share url), resolved from the Broadcast's media key.
func (s *Server) broadcastStream(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "broadcastId")
	s.serveRead(w, r, false, "LiveVideoStreamStatus", func(c *xapi.XClient) (any, string, error) {
		st, err := c.BroadcastStreamStatus(id)
		return st, "", err
	})
}

// communityMedia returns a community's media-only timeline.
func (s *Server) communityMedia(w http.ResponseWriter, r *http.Request) {
	id, count, cursor := chi.URLParam(r, "communityId"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "CommunityMediaTimeline", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return rawByVars(c, "CommunityMediaTimeline", map[string]any{"communityId": id}, cursor, count)
		}
		return asRead(c.CommunityMedia(id, count, cursor))
	})
}

// communityHashtag returns a community's timeline filtered to one hashtag. The
// {tag} is sent without a leading '#'.
func (s *Server) communityHashtag(w http.ResponseWriter, r *http.Request) {
	id, tag := chi.URLParam(r, "communityId"), strings.TrimPrefix(chi.URLParam(r, "tag"), "#")
	count, cursor := countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "CommunityHashtagsTimeline", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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
	id, count, cursor := chi.URLParam(r, "folderId"), countParam(r), cursorParam(r)
	s.serveRead(w, r, true, "BookmarkFolderTimeline", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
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
		if wantsRaw(r) {
			return rawByVars(c, "Bookmarks", map[string]any{}, cursor, count)
		}
		return asRead(c.Bookmarks(count, cursor))
	})
}

// suggestions serves who-to-follow recommendations (account-scoped):
// everyone on /suggestions, creators only on /suggestions/creators.
func (s *Server) suggestions(creatorOnly bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		count, cursor := countParam(r), cursorParam(r)
		s.serveRead(w, r, true, "ConnectTabTimeline", func(c *xapi.XClient) (any, string, error) {
			return asRead(c.Suggestions(creatorOnly, count, cursor))
		})
	}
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
		if wantsRaw(r) {
			return rawForUser(c, "ListOwnerships", handle, func(uid string) map[string]any {
				return map[string]any{"userId": uid, "isListMemberTargetUserId": uid}
			}, cursor, count)
		}
		return asRead(c.UserLists(handle, count, cursor))
	}, handleLookup(handle)...)
}

// userListMemberships serves the lists a user is a member of.
func (s *Server) userListMemberships(w http.ResponseWriter, r *http.Request) {
	handle, count, cursor := chi.URLParam(r, "handle"), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "ListMemberships", func(c *xapi.XClient) (any, string, error) {
		if wantsRaw(r) {
			return s.rawUID(c, "ListMemberships", handle, cursor, count)
		}
		return asRead(c.ListMemberships(handle, count, cursor))
	}, handleLookup(handle)...)
}

// analytics serves the account's analytics overview (account-scoped). The time
// window, granularity and metric set come from the body; the response shape
// varies per metric set, so it is returned raw.
func (s *Server) analytics(w http.ResponseWriter, r *http.Request) {
	var b analyticsBody
	if !readQuery(w, r, &b) {
		return
	}
	granularity, metrics := b.params()
	s.serveRead(w, r, true, "AccountOverviewQuery", func(c *xapi.XClient) (any, string, error) {
		out, err := c.Analytics(b.FromTime, b.ToTime, granularity, metrics, b.VerifiedFollowers)
		return out, "", err
	})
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
	id, cursor := chi.URLParam(r, "conversationId"), cursorParam(r)
	s.serveRead(w, r, true, "DMConversation", func(c *xapi.XClient) (any, string, error) {
		conv, err := c.Conversation(id, cursor)
		return conv, "", err
	})
}

// jobSearch searches X Jobs from the filters of a jobSearchBody.
func (s *Server) jobSearch(w http.ResponseWriter, r *http.Request) {
	var b jobSearchBody
	if !readQuery(w, r, &b) {
		return
	}
	f, count, cursor := b.filter(), countParam(r), cursorParam(r)
	s.serveRead(w, r, false, "JobSearchQueryScreenJobsQuery", func(c *xapi.XClient) (any, string, error) {
		return asRead(c.JobSearch(f, count, cursor))
	})
}

// jobDetails returns one job by id.
func (s *Server) jobDetails(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "jobId")
	s.serveRead(w, r, false, "JobScreenQuery", func(c *xapi.XClient) (any, string, error) {
		j, err := c.JobDetails(id)
		return j, "", err
	})
}

// jobLocations returns location suggestions for the body's query.
func (s *Server) jobLocations(w http.ResponseWriter, r *http.Request) {
	var b jobLocationsBody
	if !readQuery(w, r, &b) {
		return
	}
	query := b.Query
	s.serveRead(w, r, false, "LocationSelectorQuery", func(c *xapi.XClient) (any, string, error) {
		locs, err := c.JobLocations(query)
		return locs, "", err
	})
}

// home serves the ranked home timeline on /home, or the chronological
// Following one on /home/following.
func (s *Server) home(latest bool) http.HandlerFunc {
	op := "HomeTimeline"
	if latest {
		op = "HomeLatestTimeline"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		count, cursor := countParam(r), cursorParam(r)
		s.serveRead(w, r, true, op, func(c *xapi.XClient) (any, string, error) {
			if wantsRaw(r) {
				return rawByVars(c, op, map[string]any{}, cursor, count)
			}
			if latest {
				return asRead(c.HomeLatest(count, cursor))
			}
			return asRead(c.Home(count, cursor))
		})
	}
}
