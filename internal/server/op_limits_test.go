package server

import (
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// The rule these tests check is x.com's: it limits each operation by itself, so
// what one reply says holds for the operation that gave the reply and no other.

// limitFake is x.com with a limit of 50 per operation. It records "op token"
// for every request.
type limitFake struct {
	tls_client.HttpClient
	left    map[string]int    // remaining requests a reply of the op names; 40 when not set
	refused map[string]string // op -> auth_tokens, separated by spaces, that get a 429 on it
	served  []string
}

const limitUser = `{"__typename":"User","rest_id":"12","core":{"screen_name":"example_user","name":"Example"},"legacy":{"description":"Hallo"}}`

func (f *limitFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	op := path.Base(req.URL.Path)
	token := tokensOf([]string{strings.Join(req.Header["cookie"], "; ")})[0]
	f.served = append(f.served, op+" "+token)
	left, named := f.left[op]
	if !named {
		left = 40
	}
	h := fhttp.Header{}
	h.Set("x-rate-limit-limit", "50")
	h.Set("x-rate-limit-remaining", strconv.Itoa(left))
	h.Set("x-rate-limit-reset", strconv.FormatInt(time.Now().Add(10*time.Minute).Unix(), 10))
	if slices.Contains(strings.Fields(f.refused[op]), token) {
		return latestReply(http.StatusTooManyRequests, h, `{"errors":[{"code":88,"message":"Rate limit exceeded."}]}`), nil
	}
	return latestReply(http.StatusOK, h, limitReply(op)), nil
}

// limitReply is a success reply of op, as far as these tests need one.
func limitReply(op string) string {
	switch op {
	case "UserByScreenName", "UserByRestId":
		return `{"data":{"user":{"result":` + limitUser + `}}}`
	case "UserTweets":
		return `{"data":{"user":{"result":{"timeline":{"timeline":{"instructions":[{"type":"TimelineAddEntries","entries":[]}]}}}}}}`
	case "upload.json":
		return `{"media_id_string":"5"}`
	}
	return `{"data":{}}`
}

// limitServer serves the accounts alice and bob, whose auth_token is their
// label, through fake. Rotation starts with alice.
func limitServer(t *testing.T, fake *limitFake) (*Server, *store.Store) {
	t.Helper()
	st := openPoolStore(t)
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	for _, label := range []string{"alice", "bob"} {
		if _, err := st.CreateAccount(label, label, "ct0", true); err != nil {
			t.Fatalf("create account %s: %v", label, err)
		}
	}
	return NewServer(st, xapi.NewSessionWithClient(fake, "pinned")), st
}

// wantLocks checks the ops an account rests on, in any order.
func wantLocks(t *testing.T, st *store.Store, label string, want ...string) {
	t.Helper()
	got := locksOf(t, st, label)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s rests on %v, want %v", label, got, want)
	}
}

// TestReadRestsOnTheOpThatRanOut checks a read of two operations (the handle
// lookup, then the timeline) rests the account on the one whose reply named an
// exhausted budget, whichever came last.
func TestReadRestsOnTheOpThatRanOut(t *testing.T) {
	for _, op := range []string{"UserByScreenName", "UserTweets"} {
		s, st := limitServer(t, &limitFake{left: map[string]int{op: 0}})
		if w := sendTrends(s, "/v1/users/example_user/tweets"); w.Code != http.StatusOK {
			t.Fatalf("%s at 0: status %d, want 200: %s", op, w.Code, w.Body.String())
		}
		wantLocks(t, st, "alice", op)
	}
}

// TestRefusedLookupLeavesTheTimelineOpFree checks a 429 on the handle lookup
// rests the account on the lookup alone, and the next account answers the read.
func TestRefusedLookupLeavesTheTimelineOpFree(t *testing.T) {
	fake := &limitFake{left: map[string]int{"UserByScreenName": 0}, refused: map[string]string{"UserByScreenName": "alice"}}
	s, st := limitServer(t, fake)
	if w := sendTrends(s, "/v1/users/example_user/tweets"); w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200 from bob: %s", w.Code, w.Body.String())
	}
	if want := []string{"UserByScreenName alice", "UserByScreenName bob", "UserTweets bob"}; !slices.Equal(fake.served, want) {
		t.Errorf("served %v, want %v", fake.served, want)
	}
	wantLocks(t, st, "alice", "UserByScreenName")
}

// TestWriteRestsOnTheOpThatRanOut checks the same for writes: a follow by handle
// names the lookup, and an upload names its own requests, never an operation
// x.com does not have.
func TestWriteRestsOnTheOpThatRanOut(t *testing.T) {
	s, st := limitServer(t, &limitFake{left: map[string]int{"UserByScreenName": 0}})
	if err := st.SetSetting(store.SettingEnableWrites, "true"); err != nil {
		t.Fatalf("set enable_writes: %v", err)
	}
	if w := sendWrite(t, s, http.MethodPost, "/v1/users/example_user/follow", ""); w.Code != http.StatusOK {
		t.Fatalf("follow: status %d, want 200: %s", w.Code, w.Body.String())
	}
	wantLocks(t, st, "alice", "UserByScreenName")

	s, st = limitServer(t, &limitFake{left: map[string]int{"upload.json": 0}})
	if err := st.SetSetting(store.SettingEnableWrites, "true"); err != nil {
		t.Fatalf("set enable_writes: %v", err)
	}
	if w := sendFile(t, s, "a.png", "image/png", "\x89PNG\r\n\x1a\nrest"); w.Code != http.StatusCreated {
		t.Fatalf("upload: status %d, want 201: %s", w.Code, w.Body.String())
	}
	wantLocks(t, st, "alice", "MediaInit", "MediaAppend", "MediaFinalize")
}

// servedByAlice reports whether alice, who rests on the handle lookup, sent a
// request for one of two reads. Rotation alternates, so she does unless skipped.
func servedByAlice(t *testing.T, read func(*Server)) bool {
	t.Helper()
	fake := &limitFake{}
	s, _ := limitServer(t, fake)
	lockFor(t, s, "alice", "UserByScreenName", 10*time.Minute)
	read(s)
	read(s)
	if len(fake.served) == 0 {
		t.Error("the read sent nothing to x.com")
	}
	return slices.ContainsFunc(fake.served, func(r string) bool { return strings.HasSuffix(r, " alice") })
}

// TestHandleReadSkipsAnAccountRestingOnTheLookup checks every rotating read of
// a user: named by handle it skips an account that rests on the handle lookup,
// by id it does not. Two reads send the handle to x.com as it is and look
// nothing up, so they never skip it.
func TestHandleReadSkipsAnAccountRestingOnTheLookup(t *testing.T) {
	noLookup := []string{"/v1/users/{handle}/about", "/v1/users/{handle}/lists/{slug}"}
	notRotating := []string{"/v1/users/{handle}/tweets/syndication", "/v1/users/{handle}/followers-you-know"}
	checked := 0
	for _, rt := range (&Server{}).v1Routes() {
		if rt.Method != http.MethodGet || !strings.HasPrefix(rt.Path, "/v1/users/{handle}") || slices.Contains(notRotating, rt.Path) {
			continue
		}
		checked++
		for _, user := range []string{"example_user", "12"} {
			target := strings.NewReplacer("{handle}", user, "{slug}", "news", "{lang}", "en").Replace(rt.Path)
			want := user == "12" || slices.Contains(noLookup, rt.Path)
			if got := servedByAlice(t, func(s *Server) { sendTrends(s, target) }); got != want {
				t.Errorf("GET %s: served by the resting account = %v, want %v", target, got, want)
			}
		}
	}
	if checked < 20 {
		t.Errorf("checked %d routes, want every rotating read of a user", checked)
	}
}

// TestUserFeedSkipsAnAccountRestingOnTheLookup checks the read behind a saved
// user feed, which has no route of its own, follows the same rule.
func TestUserFeedSkipsAnAccountRestingOnTheLookup(t *testing.T) {
	feed := store.Feed{ID: 1, Kind: feedUser, Target: "example_user", Count: 20}
	if servedByAlice(t, func(s *Server) { s.readFeed(apiReq(http.MethodGet, "/feeds/1"), feed) }) {
		t.Error("the feed read used the account that rests on the handle lookup")
	}
}

// TestHandleReadWaitsForBothOps checks the wait a handle read names: the first
// account past its locks on both the lookup and the timeline. With none free the
// read is a 503 and asks x.com nothing; a read by id goes on.
func TestHandleReadWaitsForBothOps(t *testing.T) {
	fake := &limitFake{}
	s, _ := limitServer(t, fake)
	lockFor(t, s, "alice", "UserTweets", 2*time.Minute)
	lockFor(t, s, "alice", "UserByScreenName", 10*time.Minute)
	lockFor(t, s, "bob", "UserByScreenName", 5*time.Minute)
	w := sendTrends(s, "/v1/users/example_user/tweets")
	if w.Code != http.StatusServiceUnavailable || len(fake.served) != 0 {
		t.Fatalf("status %d after %v, want 503 with nothing sent: %s", w.Code, fake.served, w.Body.String())
	}
	wantWait(t, w.Header().Get("Retry-After"), 5*time.Minute)
	if w := sendTrends(s, "/v1/users/12/tweets"); w.Code != http.StatusOK {
		t.Errorf("read by id: status %d, want 200 from bob: %s", w.Code, w.Body.String())
	}
}

// TestRefusedHandleReadNamesThePoolsWait checks a read three accounts refused
// tells the client to come back when the fourth, which rests on the lookup, is
// free.
func TestRefusedHandleReadNamesThePoolsWait(t *testing.T) {
	s, st := limitServer(t, &limitFake{refused: map[string]string{"UserTweets": "alice bob carol"}})
	for _, label := range []string{"carol", "dave"} {
		if _, err := st.CreateAccount(label, label, "ct0", true); err != nil {
			t.Fatalf("create account %s: %v", label, err)
		}
	}
	lockFor(t, s, "dave", "UserByScreenName", 5*time.Minute)
	w := sendTrends(s, "/v1/users/example_user/tweets")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429: %s", w.Code, w.Body.String())
	}
	wantWait(t, w.Header().Get("Retry-After"), 5*time.Minute)
}

// wantWait checks a Retry-After value names want, less the seconds the test took.
func wantWait(t *testing.T, header string, want time.Duration) {
	t.Helper()
	got, err := strconv.Atoi(header)
	if err != nil {
		t.Fatalf("Retry-After %q: %v", header, err)
	}
	if d := want - time.Duration(got)*time.Second; d < 0 || d > 30*time.Second {
		t.Errorf("Retry-After %d s, want %v", got, want)
	}
}

// TestProfileByIDRestsOnItsOwnOp checks an account refused on a profile read by
// id is skipped by the next read by id, and still serves a read by handle,
// which is another operation of x.com.
func TestProfileByIDRestsOnItsOwnOp(t *testing.T) {
	for _, target := range []string{"/v1/users/12", "/v1/users/12/id"} {
		fake := &limitFake{refused: map[string]string{"UserByRestId": "alice"}}
		s, st := limitServer(t, fake)
		for range 3 {
			if w := sendTrends(s, target); w.Code != http.StatusOK {
				t.Fatalf("GET %s: status %d, want 200: %s", target, w.Code, w.Body.String())
			}
		}
		if want := []string{"UserByRestId alice", "UserByRestId bob", "UserByRestId bob", "UserByRestId bob"}; !slices.Equal(fake.served, want) {
			t.Errorf("GET %s: served %v, want %v", target, fake.served, want)
		}
		wantLocks(t, st, "alice", "UserByRestId")

		fake.served = nil
		for range 2 {
			if w := sendTrends(s, "/v1/users/example_user"); w.Code != http.StatusOK {
				t.Fatalf("read by handle: status %d, want 200: %s", w.Code, w.Body.String())
			}
		}
		if !slices.Contains(fake.served, "UserByScreenName alice") {
			t.Errorf("served %v; want alice to still read by handle", fake.served)
		}
	}
}
