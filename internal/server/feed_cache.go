package server

import (
	"bytes"
	"log"
	"net/http"
	"sync"
	"time"
)

// A leaked feed address must not let anyone drain the accounts, so each feed
// reads x.com at most once per feedTTL, and a failed read is kept for
// feedFailTTL before the next try.
const (
	feedTTL     = 5 * time.Minute
	feedFailTTL = 30 * time.Second
)

// feedResult is one feed read as the feed address answers it.
type feedResult struct {
	status      int
	contentType string
	retryAfter  string // Retry-After of a failed read, "" when the wait is unknown
	body        []byte
}

// feedFailed answers a read that failed before it reached x.com.
var feedFailed = feedResult{
	status:      http.StatusInternalServerError,
	contentType: jsonContentType,
	body:        []byte(`{"message":"feed read failed"}`),
}

// feedFailure logs err and returns feedFailed.
func feedFailure(err error) feedResult {
	log.Printf("feeds: %v", err)
	return feedFailed
}

// write sends the result. Only a successful read may be cached by the reader
// or a proxy, for the time the server keeps it.
func (f feedResult) write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", f.contentType)
	if f.status == http.StatusOK {
		w.Header().Set("Cache-Control", "max-age=300")
	} else {
		w.Header().Set("Cache-Control", "no-store")
	}
	if f.retryAfter != "" {
		w.Header().Set("Retry-After", f.retryAfter)
	}
	w.WriteHeader(f.status)
	if _, err := w.Write(f.body); err != nil {
		log.Printf("feeds: write reply: %v", err)
	}
}

// feedEntry is one feed's cached read. ready closes when res is filled.
type feedEntry struct {
	ready   chan struct{}
	res     feedResult
	expires time.Time
}

// feedCache keeps each feed's last read and runs one read at a time per feed:
// a request that comes while a read runs waits for it.
type feedCache struct {
	mu      sync.Mutex
	entries map[int64]*feedEntry
	now     func() time.Time
}

func newFeedCache() *feedCache {
	return &feedCache{entries: map[int64]*feedEntry{}, now: time.Now}
}

// get returns the feed's cached read while it is fresh, waits for a read in
// flight, or runs fill and keeps its result.
func (c *feedCache) get(id int64, fill func() feedResult) feedResult {
	c.mu.Lock()
	if e, ok := c.entries[id]; ok {
		select {
		case <-e.ready:
			if c.now().Before(e.expires) {
				c.mu.Unlock()
				return e.res
			}
		default:
			c.mu.Unlock()
			<-e.ready
			return e.res
		}
	}
	c.sweep()
	e := &feedEntry{ready: make(chan struct{})}
	c.entries[id] = e
	c.mu.Unlock()

	// A fill that panics leaves this failure, so waiters are not stuck.
	e.res = feedFailed
	defer func() {
		ttl := feedFailTTL
		if e.res.status == http.StatusOK {
			ttl = feedTTL
		}
		e.expires = c.now().Add(ttl)
		close(e.ready)
	}()
	e.res = fill()
	return e.res
}

// sweep forgets every finished read past its time. A feed deleted in the panel,
// or with its key, is never read again, so without this its last reply would
// stay in memory until the server stops. The caller holds c.mu.
func (c *feedCache) sweep() {
	now := c.now()
	for id, e := range c.entries {
		select {
		case <-e.ready:
			if !now.Before(e.expires) {
				delete(c.entries, id)
			}
		default:
		}
	}
}

// drop forgets a deleted feed's read.
func (c *feedCache) drop(id int64) {
	c.mu.Lock()
	delete(c.entries, id)
	c.mu.Unlock()
}

// bufferedResponse keeps a reply in memory, so a feed read can be cached
// before it is sent.
type bufferedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (b *bufferedResponse) Header() http.Header { return b.header }

func (b *bufferedResponse) WriteHeader(code int) {
	if b.status == 0 {
		b.status = code
	}
}

func (b *bufferedResponse) Write(p []byte) (int, error) {
	b.WriteHeader(http.StatusOK)
	return b.body.Write(p)
}

// result turns the kept reply into a feedResult.
func (b *bufferedResponse) result() feedResult {
	if b.status == 0 {
		b.status = http.StatusOK
	}
	return feedResult{status: b.status, contentType: b.header.Get("Content-Type"),
		retryAfter: b.header.Get("Retry-After"), body: b.body.Bytes()}
}
