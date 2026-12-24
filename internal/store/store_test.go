package store

import (
	"path/filepath"
	"testing"
	"time"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	return s
}

func TestSettingsRoundtrip(t *testing.T) {
	s := openTemp(t)
	got, err := s.GetSetting(SettingProxy, "def")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got != "def" {
		t.Errorf("missing key should return default, got %q", got)
	}
	if err := s.SetSetting(SettingEnableWrites, "true"); err != nil {
		t.Fatalf("set: %v", err)
	}
	if !s.GetSettingBool(SettingEnableWrites, false) {
		t.Errorf("enable_writes should be true")
	}
}

// twoAccountStore returns a store holding acc1 and acc2, and acc1's id. The
// per-op locking tests all start from this shape.
func twoAccountStore(t *testing.T) (*Store, int64) {
	t.Helper()
	s := openTemp(t)
	id1, err := s.CreateAccount("acc1", "at1", "ct1", true)
	if err != nil {
		t.Fatalf("create acc1: %v", err)
	}
	if _, err := s.CreateAccount("acc2", "at2", "ct2", true); err != nil {
		t.Fatalf("create acc2: %v", err)
	}
	return s, id1
}

// lockOp locks an account for one op until when, failing the test on error.
func lockOp(t *testing.T, s *Store, id int64, op string, when time.Time) {
	t.Helper()
	if err := s.LockAccountOp(id, op, when); err != nil {
		t.Fatalf("lock %s: %v", op, err)
	}
}

// availableFor lists the accounts rotation may use for op, failing the test on
// a read error.
func availableFor(t *testing.T, s *Store, op string) []Account {
	t.Helper()
	got, err := s.ListAvailableAccountsForOps(op)
	if err != nil {
		t.Fatalf("available for %s: %v", op, err)
	}
	return got
}

// TestPerOpLockingScopesToOp verifies a lock hides the account from that op only.
func TestPerOpLockingScopesToOp(t *testing.T) {
	s, id1 := twoAccountStore(t)
	lockOp(t, s, id1, "SearchTimeline", time.Now().Add(time.Hour))

	if got := availableFor(t, s, "SearchTimeline"); len(got) != 1 || got[0].Label != "acc2" {
		t.Errorf("SearchTimeline available = %v, want [acc2]", got)
	}
	if got := availableFor(t, s, "UserTweets"); len(got) != 2 {
		t.Errorf("UserTweets available = %d, want 2", len(got))
	}
}

// TestPerOpLockingExpires verifies an expired lock frees the account again.
func TestPerOpLockingExpires(t *testing.T) {
	s, id1 := twoAccountStore(t)
	lockOp(t, s, id1, "SearchTimeline", time.Now().Add(-time.Minute))

	if got := availableFor(t, s, "SearchTimeline"); len(got) != 2 {
		t.Errorf("after expiry SearchTimeline available = %d, want 2", len(got))
	}
}

// TestPerOpLockingClearedOnDelete verifies deleting an account drops its locks.
func TestPerOpLockingClearedOnDelete(t *testing.T) {
	s, id1 := twoAccountStore(t)
	lockOp(t, s, id1, "SearchTimeline", time.Now().Add(time.Hour))

	if err := s.DeleteAccount(id1); err != nil {
		t.Fatalf("delete: %v", err)
	}
	locks, err := s.ActiveLocksByAccount()
	if err != nil {
		t.Fatalf("active locks: %v", err)
	}
	if len(locks[id1]) != 0 {
		t.Errorf("deleted account still has locks: %v", locks[id1])
	}
}

// TestDeleteAccountDisablesBoundKeys checks a key bound to a deleted account
// stops working: enabled and without its account it could act as every other
// one. A key that was not bound to the account stays enabled.
func TestDeleteAccountDisablesBoundKeys(t *testing.T) {
	s, id1 := twoAccountStore(t)
	for key, bound := range map[string]*int64{"k-bound": &id1, "k-free": nil} {
		if _, err := s.CreateAPIKey(key, key, true, bound); err != nil {
			t.Fatalf("create key: %v", err)
		}
	}
	if err := s.DeleteAccount(id1); err != nil {
		t.Fatalf("delete: %v", err)
	}
	for key, want := range map[string]bool{"k-bound": false, "k-free": true} {
		k, err := s.GetAPIKeyByKey(key)
		if err != nil {
			t.Fatalf("get %s: %v", key, err)
		}
		if k.Enabled != want {
			t.Errorf("%s enabled = %v after the delete, want %v", key, k.Enabled, want)
		}
	}
}

func TestAPIKeyLookup(t *testing.T) {
	s := openTemp(t)
	if _, err := s.CreateAPIKey("k1", "secret123", true, nil); err != nil {
		t.Fatalf("create key: %v", err)
	}
	k, err := s.GetAPIKeyByKey("secret123")
	if err != nil || !k.CanWrite || !k.Enabled {
		t.Fatalf("lookup = %+v, %v", k, err)
	}
}

func TestAdminAndSession(t *testing.T) {
	s := openTemp(t)
	n, err := s.CountAdmins()
	if err != nil {
		t.Fatalf("count admins: %v", err)
	}
	if n != 0 {
		t.Fatalf("fresh db should have 0 admins, got %d", n)
	}
	id, err := s.CreateAdmin("root", "hash")
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	u := AdminUser{ID: id, PasswordHash: "hash"}
	if err := s.CreateSession("sess1", u, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create session: %v", err)
	}
	if got, ok := s.SessionAdminID("sess1"); !ok || got != id {
		t.Errorf("session lookup failed: %d, %v", got, ok)
	}
	// Expired session is rejected.
	if err := s.CreateSession("sess2", u, time.Now().Add(-time.Hour)); err != nil {
		t.Fatalf("create expired session: %v", err)
	}
	if _, ok := s.SessionAdminID("sess2"); ok {
		t.Errorf("expired session should be rejected")
	}
}

func TestLogInsertAndList(t *testing.T) {
	s := openTemp(t)
	up := 200
	err := s.InsertLog(RequestLog{
		Method: "GET", Path: "/v1/users/example_user", Status: 200,
		DurationMS: 12, UpstreamStatus: &up, RemoteIP: "127.0.0.1",
	})
	if err != nil {
		t.Fatalf("insert log: %v", err)
	}
	logs, err := s.ListLogs(LogFilter{Limit: 10})
	if err != nil || len(logs) != 1 || logs[0].Path != "/v1/users/example_user" {
		t.Fatalf("list logs = %+v, %v", logs, err)
	}
}

func TestDailyUsageCounter(t *testing.T) {
	s := openTemp(t)
	id, err := s.CreateAccount("d1", "a", "c", true)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	for range 3 {
		if ok, err := s.UseAccount(id, 0); err != nil || !ok {
			t.Fatalf("use without a cap: %v, %v", ok, err)
		}
	}
	a, err := s.GetAccount(id)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if a.DailyCount != 3 {
		t.Errorf("DailyCount = %d, want 3", a.DailyCount)
	}
	if a.DailyDate != DailyStamp(time.Now()) {
		t.Errorf("DailyDate = %q, want today", a.DailyDate)
	}
}

// TestDailyCapEndsWithTheDay checks an account at its cap is refused without a
// further count, and starts again at 1 on the next UTC day.
func TestDailyCapEndsWithTheDay(t *testing.T) {
	s := openTemp(t)
	id, err := s.CreateAccount("d1", "a", "c", true)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	use := func(want bool, count int) {
		t.Helper()
		ok, err := s.UseAccount(id, 2)
		if err != nil || ok != want {
			t.Errorf("use = %v, %v; want %v", ok, err, want)
		}
		if a, err := s.GetAccount(id); err != nil || a.DailyCount != count {
			t.Errorf("count = %d, %v; want %d", a.DailyCount, err, count)
		}
	}
	use(true, 1)
	use(true, 2)
	use(false, 2)
	execAll(t, s, `UPDATE accounts SET daily_date = '2026-01-01'`)
	use(true, 1)
}
