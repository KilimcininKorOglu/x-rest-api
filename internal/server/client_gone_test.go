package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// goneFake is x.com for a request whose caller closes its connection (leave)
// while x.com works on it, or that ends for cause when one is set. The request
// ends with its own context, and is answered with body after wait otherwise.
type goneFake struct {
	tls_client.HttpClient
	cause error
	leave func()
	wait  time.Duration
	body  string
	calls int
}

func (f *goneFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	f.calls++
	f.leave()
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-time.After(f.wait):
		return latestReply(http.StatusOK, fhttp.Header{}, f.body), nil
	}
}

// sendAndLeave serves one request of a caller that leaves while f works on it,
// on a server with the accounts alice and bob. kv are more header name and value
// pairs.
func sendAndLeave(t *testing.T, f *goneFake, method, target string, kv ...string) (*feedRig, *httptest.ResponseRecorder) {
	t.Helper()
	g := newFeedRig(t)
	if _, err := g.s.store.CreateAccount("bob", "token2", "ct0", true); err != nil {
		t.Fatalf("create account: %v", err)
	}
	if _, err := g.s.store.CreateAPIKey("writer", "k-writer", true, nil); err != nil {
		t.Fatalf("create key: %v", err)
	}
	for _, name := range []string{store.SettingEnableWrites, store.SettingPublicFallback} {
		if err := g.s.store.SetSetting(name, "true"); err != nil {
			t.Fatalf("set %s: %v", name, err)
		}
	}
	ctx, end := context.WithCancelCause(t.Context())
	defer end(nil)
	f.leave = func() { end(f.cause) }
	g.s.sess = xapi.NewSessionWithClient(f, "pinned")
	w := httptest.NewRecorder()
	req := bodyReq(method, target, "", append(kv, "Authorization", "Bearer k-writer")...)
	g.h.ServeHTTP(w, req.WithContext(ctx))
	return g, w
}

// TestReadStopsWhenItsCallerLeaves checks a closed connection ends the read at
// x.com. The account did nothing wrong, so it is not locked and no other account
// takes over, and neither the request log nor the metrics show a failure of the
// server or of x.com.
func TestReadStopsWhenItsCallerLeaves(t *testing.T) {
	for name, hdr := range map[string][]string{"rotating": nil, "pinned": {"X-Account", "alice"}} {
		t.Run(name, func(t *testing.T) {
			f := &goneFake{wait: time.Second, body: postsOnlyBody}
			g, _ := sendAndLeave(t, f, http.MethodGet, "/v1/users/12/tweets", hdr...)
			if f.calls != 1 {
				t.Errorf("x.com got %d requests, want 1", f.calls)
			}
			assertNoLocks(t, g.s, name)
			rows := loggedRows(t, g)
			if len(rows) != 1 || rows[0].Status != 499 || rows[0].UpstreamStatus != nil {
				t.Errorf("log rows %+v, want one with status 499 and no x.com status", rows)
			}
			m := g.send(http.MethodGet, "/metrics", "", "Authorization", "Bearer k-alice").Body.String()
			if strings.Contains(m, "x_rest_api_upstream_errors_total{") {
				t.Errorf("metrics count an x.com error:\n%s", m)
			}
		})
	}
}

// TestStoppingServerEndsReads checks a read the stopping server ends is a 503,
// because its caller still waits and can repeat it. The account did nothing
// wrong, so it is not locked, neither another account nor the public fallback
// takes over, and no x.com error is counted.
func TestStoppingServerEndsReads(t *testing.T) {
	for name, c := range map[string]struct {
		target string
		hdr    []string
	}{
		"rotating": {"/v1/users/12/tweets", nil},
		"pinned":   {"/v1/users/12/tweets", []string{"X-Account", "alice"}},
		"tweet":    {"/v1/tweets/20", nil},
	} {
		t.Run(name, func(t *testing.T) {
			f := &goneFake{cause: ErrStopping, wait: time.Second, body: postsOnlyBody}
			g, w := sendAndLeave(t, f, http.MethodGet, c.target, c.hdr...)
			if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "stopping") {
				t.Errorf("reply %d %s, want a 503 that says the server is stopping", w.Code, w.Body)
			}
			if f.calls != 1 {
				t.Errorf("x.com got %d requests, want 1", f.calls)
			}
			assertNoLocks(t, g.s, name)
			m := g.send(http.MethodGet, "/metrics", "", "Authorization", "Bearer k-alice").Body.String()
			if strings.Contains(m, "x_rest_api_upstream_errors_total{") {
				t.Errorf("metrics count an x.com error:\n%s", m)
			}
		})
	}
}

// TestWriteGoesOnWhenItsCallerLeaves checks a closed connection does not cut a
// write: x.com may have carried it out already, and a caller that repeats a
// write it saw fail would carry it out twice.
func TestWriteGoesOnWhenItsCallerLeaves(t *testing.T) {
	f := &goneFake{wait: 50 * time.Millisecond, body: `{"data":{"favorite_tweet":"Done"}}`}
	g, w := sendAndLeave(t, f, http.MethodPost, "/v1/tweets/20/like", "X-Account", "alice")
	if w.Code != http.StatusOK || f.calls != 1 {
		t.Errorf("status %d after %d requests, want 200 after 1: %s", w.Code, f.calls, w.Body)
	}
	assertNoLocks(t, g.s, "write")
}
