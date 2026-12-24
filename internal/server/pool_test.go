package server

import (
	"bytes"
	"log"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// captureLog redirects the standard logger into a buffer for one test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return &buf
}

func openPoolStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "pool.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	return st
}

// TestPoolLockErrorIsLogged checks that a failed lock write is reported instead
// of discarded, for both the status-driven and the header-driven lock paths.
// database/sql returns "sql: database is closed" for any call on a closed DB.
func TestPoolLockErrorIsLogged(t *testing.T) {
	st := openPoolStore(t)
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	p := NewPool(st)
	buf := captureLog(t)

	p.Fail(t.Context(), 7, "SearchTimeline", 429)
	reset := time.Now().Add(time.Hour).Unix()
	p.Observe(t.Context(), 8, "UserTweets", &xapi.RateLimit{Remaining: 0, Reset: reset})

	out := buf.String()
	for _, want := range []string{"account 7 for SearchTimeline", "account 8 for UserTweets", "sql: database is closed"} {
		if !strings.Contains(out, want) {
			t.Errorf("log %q lacks %q", out, want)
		}
	}
}

// TestPoolRefusesUnreadableDailyCap checks a stored daily cap that is not a
// number stops rotation with an error. Read as 0, it would mean "no cap" and
// hand out an account the operator capped.
func TestPoolRefusesUnreadableDailyCap(t *testing.T) {
	st := openPoolStore(t)
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	if _, err := st.CreateAccount("example_user", "at1", "ct1", true); err != nil {
		t.Fatalf("create account: %v", err)
	}
	if err := st.SetSetting(store.SettingDailyRequestLimit, "abc"); err != nil {
		t.Fatalf("set setting: %v", err)
	}

	a, err := NewPool(st).Next(t.Context(), "UserTweets")

	if err == nil {
		t.Fatalf("Next served account %d with an unreadable daily cap", a.ID)
	}
	if !strings.Contains(err.Error(), store.SettingDailyRequestLimit) {
		t.Errorf("error %q does not name %s", err, store.SettingDailyRequestLimit)
	}
}

// TestPoolLockSuccessIsSilent checks that a successful lock takes the account
// out of rotation for that op only and logs nothing.
func TestPoolLockSuccessIsSilent(t *testing.T) {
	st := openPoolStore(t)
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	id, err := st.CreateAccount("acc1", "at1", "ct1", true)
	if err != nil {
		t.Fatalf("create account: %v", err)
	}
	p := NewPool(st)
	buf := captureLog(t)

	p.Fail(t.Context(), id, "SearchTimeline", 429)

	if buf.Len() != 0 {
		t.Errorf("unexpected log: %q", buf.String())
	}
	if _, err := p.Next(t.Context(), "SearchTimeline"); err == nil {
		t.Errorf("locked account still served SearchTimeline")
	}
	if a, err := p.Next(t.Context(), "UserTweets"); err != nil || a.ID != id {
		t.Errorf("Next(UserTweets) = %v, %v; want account %d", a.ID, err, id)
	}
}
