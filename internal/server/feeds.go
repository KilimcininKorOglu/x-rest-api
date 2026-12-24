package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// Saved RSS feeds. POST /v1/feeds stores a read (a user's posts, a list or a
// search) under a random token and answers its address, /feeds/{token}, which
// a feed reader polls with no API key. Only the token's SHA-256 is stored, so
// the address is shown once. The feed reads as the key that made it: it stops
// (404) when that key is disabled or deleted.

// Feed kinds.
const (
	feedUser   = "user"
	feedList   = "list"
	feedSearch = "search"
)

// maxFeedCount is the most tweets one feed read asks for: one x.com page.
const maxFeedCount = 100

// feedLogPath stands in the request log for a feed address whose token names
// no feed: the token itself is a secret and is never logged.
const feedLogPath = "/feeds/{token}"

// feedBody is the body of POST /v1/feeds: kind and the one field it names.
type feedBody struct {
	Kind   string            `json:"kind" doc:"user, list or search."`
	Handle string            `json:"handle" doc:"With kind user: the user's handle or numeric id."`
	ListID string            `json:"list_id" doc:"With kind list: the numeric list id."`
	Search *searchFilterBody `json:"search" doc:"With kind search: the filters of POST /v1/tweets/search; the feed reads the Latest tab. Needs 'Allow new search feeds' in Settings."`
	Count  int               `json:"count" doc:"Tweets per read, 1 to 100 (default 40)."`
}

// feedCreated is the reply to POST /v1/feeds. url carries the token and is
// shown only in this reply.
type feedCreated struct {
	ID  int64  `json:"id"`
	URL string `json:"url" doc:"The feed's address; it works without an API key. It is not stored and cannot be shown again."`
}

// feedInfo is one feed in GET /v1/feeds; it never carries the token.
type feedInfo struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind" doc:"user, list or search."`
	Target    string `json:"target" doc:"The handle, the list id or the search query the feed reads."`
	Count     int    `json:"count"`
	CreatedAt string `json:"created_at" doc:"RFC 3339, UTC."`
}

// target checks the body and returns what the feed reads: the handle, the
// list id or the built search query.
func (b feedBody) target() (string, error) {
	if b.fieldsGiven() != 1 {
		return "", errors.New("give exactly one of handle, list_id or search, the one kind names")
	}
	switch b.Kind {
	case feedUser:
		if !validID(b.Handle) && !xapi.ValidHandle(b.Handle) {
			return "", errors.New("handle must be an x.com handle without @ or a numeric user id")
		}
		return b.Handle, nil
	case feedList:
		if !validID(b.ListID) {
			return "", errors.New("list_id must be a numeric list id")
		}
		return b.ListID, nil
	case feedSearch:
		if b.Search == nil {
			return "", errors.New("kind search needs search")
		}
		return b.Search.query()
	}
	return "", errors.New("kind must be user, list or search")
}

// fieldsGiven counts the target fields the body sets.
func (b feedBody) fieldsGiven() int {
	n := 0
	for _, given := range []bool{b.Handle != "", b.ListID != "", b.Search != nil} {
		if given {
			n++
		}
	}
	return n
}

// count returns the feed's tweets per read, defaultCount when not given.
func (b feedBody) count() (int, error) {
	if b.Count == 0 {
		return defaultCount, nil
	}
	if b.Count < 1 || b.Count > maxFeedCount {
		return 0, fmt.Errorf("count must be from 1 to %d", maxFeedCount)
	}
	return b.Count, nil
}

// newFeedToken returns a feed token, 32 random bytes in base64url.
func newFeedToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// feedHash is the stored form of a token: its SHA-256 in hex.
func feedHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// feedURL builds the feed's absolute address from the request's host and
// scheme. X-Forwarded-Proto counts only as http or https, the values a TLS
// proxy in front of the server sets.
func feedURL(r *http.Request, token string) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p == "http" || p == "https" {
		scheme = p
	}
	return scheme + "://" + r.Host + "/feeds/" + token
}

// requestKey returns the API key apiKeyAuth recorded, or nil.
func requestKey(r *http.Request) *store.APIKey {
	if ri := getReqInfo(r); ri != nil {
		return ri.apiKey
	}
	return nil
}

func (s *Server) createFeed(w http.ResponseWriter, r *http.Request) {
	key := requestKey(r)
	if key == nil {
		writeError(w, http.StatusUnauthorized, "missing Authorization Bearer key")
		return
	}
	var b feedBody
	if !readQuery(w, r, &b) {
		return
	}
	target, err := b.target()
	if refuse(w, err) {
		return
	}
	count, err := b.count()
	if refuse(w, err) {
		return
	}
	// Search feeds poll SearchTimeline, which x.com watches for bot-like
	// traffic; creating one is opt-in, and saved search feeds keep serving.
	if b.Kind == feedSearch && !s.store.GetSettingBool(store.SettingEnableSearchFeeds, false) {
		writeError(w, http.StatusForbidden, "search feeds are disabled; enable 'Allow new search feeds' in /admin Settings")
		return
	}
	token, err := newFeedToken()
	if err != nil {
		fail(w, r, fmt.Errorf("feed token: %w", err))
		return
	}
	id, err := s.store.CreateFeed(key.ID, feedHash(token), b.Kind, target, count)
	if err != nil {
		fail(w, r, fmt.Errorf("store feed: %w", err))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"data": feedCreated{ID: id, URL: feedURL(r, token)}})
}

func (s *Server) listFeeds(w http.ResponseWriter, r *http.Request) {
	key := requestKey(r)
	if key == nil {
		writeError(w, http.StatusUnauthorized, "missing Authorization Bearer key")
		return
	}
	feeds, err := s.store.FeedsForKey(key.ID)
	if err != nil {
		fail(w, r, fmt.Errorf("list feeds: %w", err))
		return
	}
	out := make([]feedInfo, 0, len(feeds))
	for _, f := range feeds {
		out = append(out, feedInfo{ID: f.ID, Kind: f.Kind, Target: f.Target, Count: f.Count, CreatedAt: f.Created.UTC().Format(time.RFC3339)})
	}
	writeResult(w, r, out, "")
}

func (s *Server) deleteFeed(w http.ResponseWriter, r *http.Request) {
	key := requestKey(r)
	if key == nil {
		writeError(w, http.StatusUnauthorized, "missing Authorization Bearer key")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "feedId"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "feedId must be a numeric id")
		return
	}
	err = s.store.DeleteFeedForKey(id, key.ID)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no feed of this key has that id")
		return
	}
	if err != nil {
		fail(w, r, fmt.Errorf("delete feed: %w", err))
		return
	}
	s.feedCache.drop(id)
	writeData(w, map[string]string{"status": "deleted"})
}

// serveFeed answers GET /feeds/{token} with RSS 2.0. It looks the token up on
// every request, before the cache, so a feed stops as soon as its key is
// disabled or deleted; a hit serves the cached read for feedTTL.
func (s *Server) serveFeed(w http.ResponseWriter, r *http.Request) {
	ri := getReqInfo(r)
	if ri != nil {
		ri.logPath = feedLogPath
	}
	// The log path is set first, so a refused request logs no token either.
	if refuseQuery(w, r) {
		return
	}
	f, err := s.store.FeedByTokenHash(feedHash(chi.URLParam(r, "token")))
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no feed has this address")
		return
	}
	if err != nil {
		log.Printf("feeds: look up a token: %v", err)
		writeError(w, http.StatusInternalServerError, "feed lookup failed")
		return
	}
	if ri != nil {
		ri.logPath = "/feeds/" + strconv.FormatInt(f.ID, 10)
		ri.apiKey = &store.APIKey{ID: f.APIKeyID, Name: f.KeyName}
	}
	res := s.feedCache.get(f.ID, func() feedResult { return s.readFeed(r, f) })
	res.write(w)
}

// readFeed runs the feed's read as a request of its own, so nothing the
// anonymous caller sent (X-Account, X-Cursor, X-Count, Accept) reaches it: the
// read rotates accounts, asks for the feed's count and answers RSS.
func (s *Server) readFeed(r *http.Request, f store.Feed) feedResult {
	ctx := context.WithoutCancel(r.Context())
	ctx = context.WithValue(ctx, formatKey, reqFormat{media: mediaRSS, count: f.Count})
	ctx = context.WithValue(ctx, rssMetaKey, feedRSSMeta(f))
	ir, err := http.NewRequestWithContext(ctx, http.MethodGet, "/feeds/"+strconv.FormatInt(f.ID, 10), nil)
	if err != nil {
		return feedFailure(fmt.Errorf("feed request: %w", err))
	}
	op, read := feedRead(f)
	var also []string
	if f.Kind == feedUser {
		also = handleLookup(f.Target)
	}
	buf := &bufferedResponse{header: http.Header{}}
	s.serveRead(buf, ir, false, op, read, also...)
	return buf.result()
}

// feedRead returns the op and the read of the feed's kind.
func feedRead(f store.Feed) (string, readFn) {
	switch f.Kind {
	case feedList:
		return "ListLatestTweetsTimeline", func(c *xapi.XClient) (any, string, error) {
			return asRead(c.ListTweets(f.Target, f.Count, ""))
		}
	case feedSearch:
		return "SearchTimeline", func(c *xapi.XClient) (any, string, error) {
			return asRead(c.Search(f.Target, "Latest", f.Count, ""))
		}
	}
	return "UserTweets", func(c *xapi.XClient) (any, string, error) {
		return asRead(c.UserTweets(f.Target, f.Count, ""))
	}
}

// rssChannelMeta is the channel title and link of an RSS reply.
type rssChannelMeta struct{ title, link string }

// feedRSSMeta names the channel after what the feed reads, never after its
// address, which holds the token.
func feedRSSMeta(f store.Feed) rssChannelMeta {
	switch f.Kind {
	case feedList:
		return rssChannelMeta{"List " + f.Target, "https://x.com/i/lists/" + f.Target}
	case feedSearch:
		return rssChannelMeta{"Search: " + f.Target, "https://x.com/search?f=live&q=" + url.QueryEscape(f.Target)}
	}
	return rssChannelMeta{"@" + f.Target, "https://x.com/" + url.PathEscape(f.Target)}
}
