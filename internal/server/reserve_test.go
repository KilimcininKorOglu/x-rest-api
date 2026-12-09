package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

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
	NewPool(st).Observe(id, "UserTweets", &xapi.RateLimit{Limit: limit, Remaining: remaining, Reset: reset})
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
