package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// userFeed is a feed of user 12's posts, one per read, so one x.com page of
// postsOnlyBody fills it.
const userFeed = `{"kind":"user","handle":"12","count":1}`

// feedRig is the full router over a store at a known path: the account alice,
// the keys k-alice and k-bob, x.com faked by rec and the access log kept in
// access.
type feedRig struct {
	t        *testing.T
	h        http.Handler
	s        *Server
	rec      *opRecorder
	dbPath   string
	access   *bytes.Buffer
	aliceKey int64
	bobKey   int64
}

func newFeedRig(t *testing.T) *feedRig {
	t.Helper()
	g := &feedRig{t: t, rec: &opRecorder{t: t, body: postsOnlyBody}, access: &bytes.Buffer{}}
	g.dbPath = filepath.Join(t.TempDir(), "feeds.db")
	st, err := store.Open(g.dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	if _, err := st.CreateAccount("alice", "token", "ct0", true); err != nil {
		t.Fatalf("create account: %v", err)
	}
	if g.aliceKey, err = st.CreateAPIKey("alice-key", "k-alice", false, nil); err != nil {
		t.Fatalf("create key: %v", err)
	}
	if g.bobKey, err = st.CreateAPIKey("bob-key", "k-bob", false, nil); err != nil {
		t.Fatalf("create key: %v", err)
	}
	g.s = NewServer(st, xapi.NewSessionWithClient(g.rec, "pinned"))
	g.s.accessLog = g.access
	if g.h, err = g.s.Routes(http.NotFoundHandler()); err != nil {
		t.Fatalf("routes: %v", err)
	}
	return g
}

// send serves one request; kv are header name and value pairs.
func (g *feedRig) send(method, target, body string, kv ...string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, bodyReq(method, target, body, kv...))
	return w
}

// create makes a feed as the key and returns its id and token.
func (g *feedRig) create(key, body string) (int64, string) {
	g.t.Helper()
	w := g.send(http.MethodPost, "/v1/feeds", body, "Authorization", "Bearer "+key)
	if w.Code != http.StatusCreated {
		g.t.Fatalf("create feed: status %d body %s", w.Code, w.Body.String())
	}
	var out struct {
		Data feedCreated `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		g.t.Fatalf("decode %s: %v", w.Body.String(), err)
	}
	token, ok := strings.CutPrefix(out.Data.URL, "http://example.com/feeds/")
	if !ok || token == "" {
		g.t.Fatalf("feed url %q is not http://example.com/feeds/<token>", out.Data.URL)
	}
	return out.Data.ID, token
}

// feedsOf returns the feeds the key's GET /v1/feeds lists.
func (g *feedRig) feedsOf(key string) []feedInfo {
	g.t.Helper()
	w := g.send(http.MethodGet, "/v1/feeds", "", "Authorization", "Bearer "+key)
	var out struct {
		Data []feedInfo `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
		g.t.Fatalf("list feeds: status %d body %s err %v", w.Code, w.Body.String(), err)
	}
	return out.Data
}

// TestFeedAddressServesRSSWithoutAKey checks the feed address answers RSS 2.0
// with no API key and takes nothing from the caller's headers: a pinned
// account, a cursor, a count and a JSON Accept are all ignored.
func TestFeedAddressServesRSSWithoutAKey(t *testing.T) {
	g := newFeedRig(t)
	_, token := g.create("k-alice", userFeed)
	w := g.send(http.MethodGet, "/feeds/"+token, "",
		"X-Account", "bob", "X-Cursor", "abc", "X-Count", "999", "Accept", "application/json")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/rss+xml") {
		t.Fatalf("status %d type %q body %s, want 200 RSS", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
	body := w.Body.String()
	for _, want := range []string{`<rss version="2.0">`, "<title>@12</title>", "Example post"} {
		if !strings.Contains(body, want) {
			t.Errorf("feed lacks %q:\n%s", want, body)
		}
	}
	if got := w.Header().Get("Cache-Control"); got != "max-age=300" {
		t.Errorf("Cache-Control %q, want max-age=300", got)
	}
	if len(g.rec.ops) != 1 || g.rec.ops[0] != "UserTweets" || g.rec.vars[0]["cursor"] != nil {
		t.Errorf("x.com got ops %v vars %v, want one UserTweets with no cursor", g.rec.ops, g.rec.vars)
	}
}

// TestFeedTokenIsStoredOnlyAsAHash checks the token is 32 random bytes and
// that neither the database nor its WAL holds it, only its SHA-256.
func TestFeedTokenIsStoredOnlyAsAHash(t *testing.T) {
	g := newFeedRig(t)
	id, token := g.create("k-alice", userFeed)
	if raw, err := base64.RawURLEncoding.DecodeString(token); err != nil || len(raw) != 32 {
		t.Errorf("token %q decodes to %d bytes (err %v), want 32", token, len(raw), err)
	}
	f, err := g.s.store.FeedByTokenHash(feedHash(token))
	if err != nil || f.ID != id {
		t.Fatalf("feed by hash: %+v %v, want feed %d", f, err, id)
	}
	for _, p := range []string{g.dbPath, g.dbPath + "-wal"} {
		data, err := os.ReadFile(p)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("read %s: %v", p, err)
		}
		if bytes.Contains(data, []byte(token)) {
			t.Errorf("%s holds the plain token", filepath.Base(p))
		}
	}
}

// TestFeedTokenStaysOutOfTheLogs checks no feed token, known or guessed,
// reaches the access log or the request log, also when the path is not clean.
func TestFeedTokenStaysOutOfTheLogs(t *testing.T) {
	g := newFeedRig(t)
	id, token := g.create("k-alice", userFeed)
	guessed := strings.Repeat("A", 43)
	for _, target := range []string{"/feeds/" + token, "/feeds/" + guessed, "//feeds/" + token} {
		g.send(http.MethodGet, target, "")
	}
	for _, secret := range []string{token, guessed} {
		if strings.Contains(g.access.String(), secret) {
			t.Errorf("access log holds a token:\n%s", g.access.String())
		}
	}
	logs, err := g.s.store.ListLogs(store.LogFilter{Limit: 50})
	if err != nil {
		t.Fatalf("list logs: %v", err)
	}
	paths := map[string]bool{}
	for _, l := range logs {
		row := l.Path + " " + l.Query + " " + l.Error
		if strings.Contains(row, token) || strings.Contains(row, guessed) {
			t.Errorf("request log row holds a token: %q", row)
		}
		paths[l.Path] = true
	}
	if want := "/feeds/" + strconv.FormatInt(id, 10); !paths[want] {
		t.Errorf("request log paths %v lack %q", paths, want)
	}
	if !strings.Contains(g.access.String(), feedLogPath) {
		t.Errorf("access log lacks %q:\n%s", feedLogPath, g.access.String())
	}
}

// TestFeedStopsWhenItsKeyStops checks a disabled key's feed answers 404 even
// while its last read is cached, and a deleted key's feed too.
func TestFeedStopsWhenItsKeyStops(t *testing.T) {
	g := newFeedRig(t)
	_, token := g.create("k-alice", userFeed)
	if w := g.send(http.MethodGet, "/feeds/"+token, ""); w.Code != http.StatusOK {
		t.Fatalf("first read: status %d", w.Code)
	}
	if err := g.s.store.UpdateAPIKey(g.aliceKey, "alice-key", false, false, nil); err != nil {
		t.Fatalf("disable key: %v", err)
	}
	if w := g.send(http.MethodGet, "/feeds/"+token, ""); w.Code != http.StatusNotFound {
		t.Errorf("disabled key: status %d, want 404", w.Code)
	}
	if err := g.s.store.DeleteAPIKey(g.aliceKey); err != nil {
		t.Fatalf("delete key: %v", err)
	}
	if w := g.send(http.MethodGet, "/feeds/"+token, ""); w.Code != http.StatusNotFound {
		t.Errorf("deleted key: status %d, want 404", w.Code)
	}
	if len(g.rec.ops) != 1 {
		t.Errorf("x.com got %v, want only the first read", g.rec.ops)
	}
}

// TestFeedDeleteNeedsItsOwnKey checks a key cannot list or delete another
// key's feed, and that the owner's delete stops the address.
func TestFeedDeleteNeedsItsOwnKey(t *testing.T) {
	g := newFeedRig(t)
	id, token := g.create("k-alice", userFeed)
	del := "/v1/feeds/" + strconv.FormatInt(id, 10)
	if w := g.send(http.MethodDelete, del, "", "Authorization", "Bearer k-bob"); w.Code != http.StatusNotFound {
		t.Errorf("bob's delete: status %d, want 404", w.Code)
	}
	if got := g.feedsOf("k-bob"); len(got) != 0 {
		t.Errorf("bob lists %+v, want none", got)
	}
	if got := g.feedsOf("k-alice"); len(got) != 1 || got[0].ID != id || got[0].Target != "12" {
		t.Errorf("alice lists %+v after bob's delete, want feed %d", got, id)
	}
	if w := g.send(http.MethodGet, "/feeds/"+token, ""); w.Code != http.StatusOK {
		t.Errorf("address after bob's delete: status %d, want 200", w.Code)
	}
	if w := g.send(http.MethodDelete, del, "", "Authorization", "Bearer k-alice"); w.Code != http.StatusOK {
		t.Errorf("alice's delete: status %d body %s, want 200", w.Code, w.Body.String())
	}
	if w := g.send(http.MethodGet, "/feeds/"+token, ""); w.Code != http.StatusNotFound {
		t.Errorf("address after alice's delete: status %d, want 404", w.Code)
	}
}

// TestFeedCreateRefusesBadBodies checks every malformed feed body is a 400
// that stores nothing.
func TestFeedCreateRefusesBadBodies(t *testing.T) {
	bodies := []string{
		`{"kind":"user"`,
		`{"kind":"user","handle":"12","cursor":"x"}`,
		`{"kind":"timeline","handle":"12"}`,
		`{"handle":"12"}`,
		`{"kind":"user","handle":"@alice"}`,
		`{"kind":"user","handle":"a_name_far_too_long"}`,
		`{"kind":"user","handle":"12","list_id":"40"}`,
		`{"kind":"user","list_id":"40"}`,
		`{"kind":"list","list_id":"abc"}`,
		`{"kind":"list","list_id":"9223372036854775808"}`,
		`{"kind":"search","search":{}}`,
		`{"kind":"search","handle":"12"}`,
		`{"kind":"user","handle":"12","count":101}`,
		`{"kind":"user","handle":"12","count":-1}`,
		`{"kind":"user","handle":"` + strings.Repeat("a", maxBodyBytes) + `"}`,
	}
	g := newFeedRig(t)
	for _, b := range bodies {
		w := g.send(http.MethodPost, "/v1/feeds", b, "Authorization", "Bearer k-alice")
		if w.Code != http.StatusBadRequest {
			t.Errorf("%.60s: status %d body %.200s, want 400", b, w.Code, w.Body.String())
		}
	}
	if got := g.feedsOf("k-alice"); len(got) != 0 {
		t.Errorf("refused bodies stored %+v", got)
	}
}

// allowSearchFeeds turns on the opt-in that lets POST /v1/feeds save a search
// feed.
func (g *feedRig) allowSearchFeeds(t *testing.T) {
	t.Helper()
	if err := g.s.store.SetSetting(store.SettingEnableSearchFeeds, "true"); err != nil {
		t.Fatalf("enable search feeds: %v", err)
	}
}

// TestFeedAcceptsEachKind checks a list and a search feed are stored with
// what they read; the search feed keeps the built query.
func TestFeedAcceptsEachKind(t *testing.T) {
	g := newFeedRig(t)
	g.allowSearchFeeds(t)
	g.create("k-alice", `{"kind":"list","list_id":"40"}`)
	g.create("k-alice", `{"kind":"search","search":{"q":"golang","from":["alice"]},"count":100}`)
	got := g.feedsOf("k-alice")
	if len(got) != 2 || got[0].Kind != "list" || got[0].Target != "40" || got[0].Count != defaultCount {
		t.Fatalf("feeds %+v, want the list feed 40 with the default count first", got)
	}
	if got[1].Kind != "search" || !strings.Contains(got[1].Target, "golang") || !strings.Contains(got[1].Target, "from:alice") || got[1].Count != 100 {
		t.Errorf("search feed %+v, want the query golang from:alice and count 100", got[1])
	}
}

// TestSearchFeedRequiresTheSetting checks a search feed is refused until the
// operator opts in, and that turning the setting off again does not stop a
// feed that is already saved.
func TestSearchFeedRequiresTheSetting(t *testing.T) {
	g := newFeedRig(t)
	body := `{"kind":"search","search":{"q":"golang"}}`
	w := g.send(http.MethodPost, "/v1/feeds", body, "Authorization", "Bearer k-alice")
	if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "Allow new search feeds") {
		t.Fatalf("search feed without the setting: status %d body %s, want 403 naming the setting", w.Code, w.Body.String())
	}
	if got := g.feedsOf("k-alice"); len(got) != 0 {
		t.Fatalf("refused search feed stored %+v", got)
	}

	g.allowSearchFeeds(t)
	_, token := g.create("k-alice", body)
	if err := g.s.store.SetSetting(store.SettingEnableSearchFeeds, "false"); err != nil {
		t.Fatalf("disable search feeds: %v", err)
	}
	if w := g.send(http.MethodGet, "/feeds/"+token, ""); w.Code != http.StatusOK {
		t.Errorf("saved search feed after disabling: status %d body %s, want 200", w.Code, w.Body.String())
	}
}

// TestFeedURLFollowsTheRequestScheme checks the address uses https behind a
// TLS listener or a proxy that says https, and ignores any other
// X-Forwarded-Proto value.
func TestFeedURLFollowsTheRequestScheme(t *testing.T) {
	cases := []struct {
		target, proto, want string
	}{
		{"/v1/feeds", "", "http://example.com/feeds/"},
		{"/v1/feeds", "https", "https://example.com/feeds/"},
		{"/v1/feeds", "javascript", "http://example.com/feeds/"},
		{"https://example.com/v1/feeds", "", "https://example.com/feeds/"},
		{"https://example.com/v1/feeds", "http", "http://example.com/feeds/"},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodPost, c.target, nil)
		if c.proto != "" {
			r.Header.Set("X-Forwarded-Proto", c.proto)
		}
		if got := feedURL(r, "tok"); got != c.want+"tok" {
			t.Errorf("%s with X-Forwarded-Proto %q: %q, want %q", c.target, c.proto, got, c.want+"tok")
		}
	}
}

// TestFeedReadIsKeptFiveMinutes checks a feed reads x.com once per feedTTL.
func TestFeedReadIsKeptFiveMinutes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := newFeedRig(t)
		_, token := g.create("k-alice", userFeed)
		g.send(http.MethodGet, "/feeds/"+token, "")
		time.Sleep(feedTTL - time.Second)
		if w := g.send(http.MethodGet, "/feeds/"+token, ""); w.Code != http.StatusOK || len(g.rec.ops) != 1 {
			t.Errorf("read inside the window: status %d ops %v, want 200 from the cache", w.Code, g.rec.ops)
		}
		time.Sleep(2 * time.Second)
		g.send(http.MethodGet, "/feeds/"+token, "")
		if len(g.rec.ops) != 2 {
			t.Errorf("read after the window: ops %v, want a second x.com read", g.rec.ops)
		}
	})
}

// TestFeedFailureIsKeptBriefly checks a failed read is answered again from
// memory for feedFailTTL, so a reader polling a broken feed does not hit
// x.com on every request.
func TestFeedFailureIsKeptBriefly(t *testing.T) {
	synctest.Test(t, feedFailureIsKeptBriefly)
}

func feedFailureIsKeptBriefly(t *testing.T) {
	g := newFeedRig(t)
	g.rec.body = `{"errors":[{"code":131,"message":"Internal error"}]}`
	_, token := g.create("k-alice", userFeed)
	first := g.send(http.MethodGet, "/feeds/"+token, "")
	calls := len(g.rec.ops)
	if first.Code == http.StatusOK || calls == 0 || first.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("failed read: status %d ops %v cache %q, want an error after x.com, no-store", first.Code, g.rec.ops, first.Header().Get("Cache-Control"))
	}
	time.Sleep(feedFailTTL - time.Second)
	if w := g.send(http.MethodGet, "/feeds/"+token, ""); w.Code != first.Code || len(g.rec.ops) != calls {
		t.Errorf("inside the window: status %d ops %d, want %d from memory with %d ops", w.Code, len(g.rec.ops), first.Code, calls)
	}
	time.Sleep(2 * time.Second)
	g.send(http.MethodGet, "/feeds/"+token, "")
	if len(g.rec.ops) == calls {
		t.Errorf("after the window: no new x.com read")
	}
}

// TestFeedCacheSharesARunningRead checks a request that comes while the
// feed's read runs waits for that read instead of starting its own.
func TestFeedCacheSharesARunningRead(t *testing.T) {
	c := newFeedCache()
	release, started := make(chan struct{}), make(chan struct{})
	done := make(chan feedResult)
	go func() {
		done <- c.get(1, func() feedResult {
			close(started)
			<-release
			return feedResult{status: http.StatusOK, body: []byte("first")}
		})
	}()
	<-started
	second := 0
	go func() {
		done <- c.get(1, func() feedResult { second++; return feedResult{status: http.StatusOK} })
	}()
	time.Sleep(50 * time.Millisecond)
	close(release)
	for range 2 {
		if res := <-done; string(res.body) != "first" {
			t.Errorf("a caller got %q, want the first read", res.body)
		}
	}
	if second != 0 {
		t.Errorf("the waiting request read x.com itself")
	}
}

// TestFeedCacheForgetsOldReads checks that the reply of a feed nobody reads
// again (deleted in the panel, or with its key) leaves memory once its time is
// over, also when no other feed is read, while a fresh reply stays.
func TestFeedCacheForgetsOldReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newFeedCache()
		ok := func() feedResult { return feedResult{status: http.StatusOK} }
		c.get(1, ok)
		time.Sleep(feedTTL - time.Minute)
		c.get(2, ok)
		time.Sleep(2 * time.Minute)
		if got := keptFeeds(c); !slices.Equal(got, []int64{2}) {
			t.Errorf("kept reads of feeds %v, want only the fresh one of feed 2", got)
		}
		time.Sleep(feedTTL)
		if got := keptFeeds(c); len(got) != 0 {
			t.Errorf("kept reads of feeds %v after their time, want none", got)
		}
	})
}

// keptFeeds returns the ids of the feeds whose read is in memory.
func keptFeeds(c *feedCache) []int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Sorted(maps.Keys(c.entries))
}

// TestFeedCacheKeepsTheNewerRead checks the end of a dropped read's time does
// not take away the read that replaced it.
func TestFeedCacheKeepsTheNewerRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := newFeedCache()
		reads := 0
		read := func() feedResult { reads++; return feedResult{status: http.StatusOK} }
		c.get(1, read)
		c.drop(1)
		time.Sleep(feedTTL - time.Minute)
		c.get(1, read)
		time.Sleep(2 * time.Minute)
		if c.get(1, read); reads != 2 {
			t.Errorf("%d reads, want 2: the second one is still fresh", reads)
		}
	})
}
