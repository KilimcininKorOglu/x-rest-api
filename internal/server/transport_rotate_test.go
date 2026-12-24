package server

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// deadProxyFake is x.com behind two accounts: requests with the dead token get
// no answer (its proxy refuses the connection), the others get a reply.
type deadProxyFake struct {
	tls_client.HttpClient
	dead   string
	served []string // auth_token of every request that got a reply
}

func (f *deadProxyFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	cookie := strings.Join(req.Header["cookie"], "; ") // set lowercase in place, so Get misses it
	if strings.Contains(cookie, "auth_token="+f.dead+";") {
		return nil, errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
	}
	f.served = append(f.served, cookie)
	return &fhttp.Response{StatusCode: http.StatusOK, Header: fhttp.Header{}, Body: io.NopCloser(strings.NewReader(rawUpstreamBody))}, nil
}

// deadProxyServer returns a server with alice (dead proxy, first in rotation)
// and bob, and its fake x.com.
func deadProxyServer(t *testing.T) (*Server, *store.Store, *deadProxyFake) {
	t.Helper()
	st := openPoolStore(t)
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	for _, a := range [][2]string{{"alice", "dead"}, {"bob", "live"}} {
		if _, err := st.CreateAccount(a[0], a[1], "ct0", true); err != nil {
			t.Fatalf("create account %s: %v", a[0], err)
		}
	}
	fake := &deadProxyFake{dead: "dead"}
	return NewServer(st, xapi.NewSessionWithClient(fake, "pinned")), st, fake
}

// readTopic sends GET /v1/topics/12 for the raw media type through the topic
// row of v1Routes, a rotating read.
func readTopic(s *Server, account string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	for _, rt := range s.v1Routes() {
		if rt.Path == "/v1/topics/{topicId}" {
			r.Get(rt.Path, rt.Handler)
		}
	}
	req := apiReq(http.MethodGet, "/v1/topics/12", "Accept", mediaRaw)
	if account != "" {
		req.Header.Set("X-Account", account)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// locksOf returns the ops an account is locked on.
func locksOf(t *testing.T, st *store.Store, label string) []string {
	t.Helper()
	a, err := st.GetAccountByLabel(label)
	if err != nil {
		t.Fatalf("GetAccountByLabel %s: %v", label, err)
	}
	locks, err := st.ActiveLocksByAccount()
	if err != nil {
		t.Fatalf("ActiveLocksByAccount: %v", err)
	}
	var ops []string
	for _, l := range locks[a.ID] {
		ops = append(ops, l.Op)
	}
	return ops
}

// TestDeadProxyRotatesToNextAccount checks a rotating read whose account x.com
// cannot be reached through (a dead proxy) is answered by the next account,
// and the dead one is locked on the op so the next reads skip it.
func TestDeadProxyRotatesToNextAccount(t *testing.T) {
	s, st, fake := deadProxyServer(t)

	rec := readTopic(s, "")

	if rec.Code != http.StatusOK || len(fake.served) != 1 || !strings.Contains(fake.served[0], "auth_token=live;") {
		t.Fatalf("status %d, replies %d; want 200 answered by bob", rec.Code, len(fake.served))
	}
	if got := locksOf(t, st, "alice"); len(got) != 1 || got[0] != "TopicByRestId" {
		t.Errorf("alice locks = %v, want [TopicByRestId]", got)
	}
	if got := locksOf(t, st, "bob"); len(got) != 0 {
		t.Errorf("bob locks = %v, want none", got)
	}
}

// TestDeadProxyPinnedReadFails checks a read pinned to the account with the
// dead proxy answers 502, does not move to another account and does not tell
// the caller the address of the proxy.
func TestDeadProxyPinnedReadFails(t *testing.T) {
	s, st, fake := deadProxyServer(t)

	rec := readTopic(s, "alice")

	if strings.Contains(rec.Body.String(), "127.0.0.1") {
		t.Errorf("body %s names the proxy", rec.Body.String())
	}
	if rec.Code != http.StatusBadGateway || len(fake.served) != 0 {
		t.Errorf("status %d, replies %d; want 502 and no other account used", rec.Code, len(fake.served))
	}
	if got := locksOf(t, st, "alice"); len(got) != 0 {
		t.Errorf("alice locks = %v after a pinned read, want none", got)
	}
}
