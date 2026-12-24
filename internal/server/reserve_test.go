package server

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	fhttp "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// observeLocked runs one Observe on a fresh account with the reserve setting
// (unset when ""), and reports whether the account got locked on the op.
func observeLocked(t *testing.T, setting string, limit, remaining int) bool {
	t.Helper()
	st := openPoolStore(t)
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	if setting != "" {
		if err := st.SetSetting(store.SettingRateLimitReserve, setting); err != nil {
			t.Fatalf("set setting: %v", err)
		}
	}
	id, err := st.CreateAccount("alice", "at1", "ct1", true)
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	reset := time.Now().Add(10 * time.Minute).Unix()
	NewPool(st).Observe(t.Context(), id, "UserTweets", &xapi.RateLimit{Limit: limit, Remaining: remaining, Reset: reset})
	locks, err := st.ActiveLocksByAccount()
	if err != nil {
		t.Fatalf("ActiveLocksByAccount: %v", err)
	}
	return len(locks[id]) > 0
}

// TestObserveKeepsReserve checks an account is taken out of rotation on an op
// once its remaining requests fall to the reserve share of x.com's limit
// (rounded up), not only at 0. The reserve is 10 percent when unset; 0 locks
// only at exhaustion. Limits 50 and 300 are the ones x.com sends for
// UserTweets and TweetDetail.
func TestObserveKeepsReserve(t *testing.T) {
	cases := []struct {
		setting          string
		limit, remaining int
		want             bool
	}{
		{"", 50, 5, true},     // default 10%: 5 of 50 left
		{"", 50, 6, false},    // one above the reserve
		{"10", 300, 30, true}, // 30 of 300 left
		{"10", 300, 31, false},
		{"10", 15, 2, true}, // 1.5 rounds up to 2
		{"10", 15, 3, false},
		{"25", 50, 13, true}, // 12.5 rounds up to 13
		{"0", 50, 1, false},  // no reserve: the last request is used
		{"0", 50, 0, true},
		{"10", 0, 1, false}, // limit unknown: lock only at 0
		{"10", 0, 0, true},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("pct=%q limit=%d remaining=%d", c.setting, c.limit, c.remaining), func(t *testing.T) {
			if got := observeLocked(t, c.setting, c.limit, c.remaining); got != c.want {
				t.Errorf("locked = %v, want %v", got, c.want)
			}
		})
	}
}

// reserveFake is x.com answering every read with a limit of 50: alice (token
// "dead") has 5 requests left until reset, at the default reserve, and bob 40.
// It records which account's cookie each request carried.
type reserveFake struct {
	tls_client.HttpClient
	reset  int64
	served []string
}

func (f *reserveFake) Do(req *fhttp.Request) (*fhttp.Response, error) {
	cookie := strings.Join(req.Header["cookie"], "; ")
	f.served = append(f.served, cookie)
	remaining := "40"
	if strings.Contains(cookie, "auth_token=dead;") {
		remaining = "5"
	}
	h := fhttp.Header{}
	h.Set("x-rate-limit-limit", "50")
	h.Set("x-rate-limit-remaining", remaining)
	h.Set("x-rate-limit-reset", strconv.FormatInt(f.reset, 10))
	return &fhttp.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(rawUpstreamBody))}, nil
}

// TestReserveSkipsAccountInRotationOnly checks the reserve end to end: a reply
// whose headers fall to the reserve takes the account out of rotation on the
// op, so the next rotating read goes to the other account, while a read pinned
// to the reserved account with X-Account still goes through.
func TestReserveSkipsAccountInRotationOnly(t *testing.T) {
	s, st, _ := deadProxyServer(t)
	fake := &reserveFake{reset: time.Now().Add(10 * time.Minute).Unix()}
	s.sess = xapi.NewSessionWithClient(fake, "pinned")

	for range 3 {
		if rec := readTopic(s, ""); rec.Code != http.StatusOK {
			t.Fatalf("rotating read: status %d, want 200", rec.Code)
		}
	}
	if got := tokensOf(fake.served); strings.Join(got, ",") != "dead,live,live" {
		t.Errorf("rotation served %v; want alice, then bob twice once alice fell to the reserve", got)
	}
	if got := locksOf(t, st, "alice"); len(got) != 1 || got[0] != "TopicByRestId" {
		t.Errorf("alice locks = %v, want [TopicByRestId]", got)
	}
	checkPinnedRead(t, s, fake)
}

// checkPinnedRead checks a read pinned to alice still gets 200 from alice.
func checkPinnedRead(t *testing.T, s *Server, fake *reserveFake) {
	t.Helper()
	pinned := readTopic(s, "alice")
	got := tokensOf(fake.served)
	if pinned.Code != http.StatusOK || len(got) != 4 || got[3] != "dead" {
		t.Errorf("pinned read: status %d, served %v; want 200 answered by alice", pinned.Code, got)
	}
}

// tokensOf returns the auth_token of each recorded cookie header.
func tokensOf(cookies []string) []string {
	out := make([]string, 0, len(cookies))
	for _, c := range cookies {
		_, rest, _ := strings.Cut(c, "auth_token=")
		token, _, _ := strings.Cut(rest, ";")
		out = append(out, token)
	}
	return out
}

// TestObserveUnreadableReserveLocksAtZero checks a stored reserve that is not a
// percent is logged and read as 0: the account is still locked at exhaustion,
// and the bad value names itself in the log.
func TestObserveUnreadableReserveLocksAtZero(t *testing.T) {
	for _, bad := range []string{"abc", "100", "-1"} {
		t.Run(bad, func(t *testing.T) {
			buf := captureLog(t)
			if observeLocked(t, bad, 50, 5) {
				t.Errorf("locked at 5 of 50 with an unreadable reserve, want the 0 rule")
			}
			if !observeLocked(t, bad, 50, 0) {
				t.Errorf("not locked at 0 with an unreadable reserve")
			}
			if !strings.Contains(buf.String(), store.SettingRateLimitReserve) {
				t.Errorf("log %q does not name %s", buf.String(), store.SettingRateLimitReserve)
			}
		})
	}
}
