package admin

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
)

// withID sets the {id} path parameter the way chi's router would.
func withID(req *http.Request, id string) *http.Request {
	rc := chi.NewRouteContext()
	rc.URLParams.Add("id", id)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, rc))
}

// hostileIDs are path ids no row can have: zero, negative, not a number,
// empty and past int64.
var hostileIDs = []string{"0", "-3", "abc", "", "99999999999999999999"}

// TestAccountDeleteRejectsHostileID checks a path id that is not a positive
// integer is refused with an error flash and deletes nothing. Before, every
// such id parsed to 0, DeleteAccount matched no row, and the flash said
// "account deleted".
func TestAccountDeleteRejectsHostileID(t *testing.T) {
	st := openStore(t)
	if _, err := st.CreateAccount("example_user", "at-0001", "ct0-0001", true); err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	h := New(st, nil, nil, nil)
	for _, id := range hostileIDs {
		t.Run(id, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.accountDelete(rec, withID(postForm("/accounts/x/delete", nil), id))
			if flash := flashOf(t, rec); !strings.HasPrefix(flash, "err|") {
				t.Errorf("flash = %q, want an err flash", flash)
			}
			accs, err := st.ListAccounts()
			if err != nil {
				t.Fatalf("ListAccounts: %v", err)
			}
			if len(accs) != 1 {
				t.Errorf("accounts after the refused delete = %d, want 1", len(accs))
			}
		})
	}
}

// TestSettingsSaveRejectsBadNumbers checks a numeric setting that is not a
// whole number of 0 or more saves nothing. Read as 0, "abc" would turn log
// retention into "keep forever" and the daily cap into "unlimited".
func TestSettingsSaveRejectsBadNumbers(t *testing.T) {
	for _, field := range []string{"log_retention_days", "daily_request_limit"} {
		for _, bad := range []string{"abc", "-1", "1.5", "99999999999999999999"} {
			t.Run(field+"="+bad, func(t *testing.T) {
				st := openStore(t)
				seed := map[string]string{
					store.SettingEnableWrites:      "false",
					store.SettingLogRetention:      "7",
					store.SettingDailyRequestLimit: "500",
				}
				for k, v := range seed {
					if err := st.SetSetting(k, v); err != nil {
						t.Fatalf("SetSetting %s: %v", k, err)
					}
				}
				h := New(st, nil, nil, nil)
				form := url.Values{"enable_writes": {"on"}, "log_retention_days": {"7"}, "daily_request_limit": {"500"}}
				form.Set(field, bad)
				rec := httptest.NewRecorder()

				h.settingsSave(rec, postForm("/settings", form))

				if flash := flashOf(t, rec); !strings.HasPrefix(flash, "err|") {
					t.Errorf("flash = %q, want an err flash", flash)
				}
				for k, want := range seed {
					got, err := st.GetSetting(k, "")
					if err != nil {
						t.Fatalf("GetSetting %s: %v", k, err)
					}
					if got != want {
						t.Errorf("%s = %q after the refused save, want %q", k, got, want)
					}
				}
			})
		}
	}
}

// TestSettingsSaveRejectsBadProxy checks a proxy the client cannot dial saves
// nothing and the flash does not repeat the password. Stored, such a value
// stopped the server at its next start, panel included.
func TestSettingsSaveRejectsBadProxy(t *testing.T) {
	const kept = "http://127.0.0.1:8080"
	for _, bad := range []string{"bad", "127.0.0.1:8080", "ftp://user:secret@127.0.0.1:21", "http://user:secret@%zz"} {
		t.Run(bad, func(t *testing.T) {
			st := openStore(t)
			if err := st.SetSetting(store.SettingProxy, kept); err != nil {
				t.Fatalf("SetSetting: %v", err)
			}
			rec := httptest.NewRecorder()

			New(st, nil, nil, nil).settingsSave(rec, postForm("/settings", url.Values{"proxy": {bad}}))

			flash := flashOf(t, rec)
			if !strings.HasPrefix(flash, "err|") || strings.Contains(flash, "secret") {
				t.Errorf("flash = %q, want an err flash without the password", flash)
			}
			got, err := st.GetSetting(store.SettingProxy, "")
			if err != nil {
				t.Fatalf("GetSetting: %v", err)
			}
			if got != kept {
				t.Errorf("proxy = %q after the refused save, want %q", got, kept)
			}
		})
	}
}

// TestCappedCountFollowsRotationRule checks the dashboard's capped count uses
// the rule rotation uses (store.OverDailyCap): an enabled account is benched
// only when its counter is for today's UTC date and has reached the limit, and
// a limit of 0 means no cap. The old count ignored the cap entirely.
func TestCappedCountFollowsRotationRule(t *testing.T) {
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	accs := []store.Account{
		{ID: 1, Enabled: true}, // never used
		{ID: 2, Enabled: true, DailyDate: "2026-03-10", DailyCount: 100}, // at the cap today
		{ID: 3, Enabled: true, DailyDate: "2026-03-10", DailyCount: 99},  // one below
		{ID: 4, Enabled: true, DailyDate: "2026-03-09", DailyCount: 500}, // yesterday's counter
		{ID: 5, Enabled: false}, // disabled
	}
	cases := []struct {
		limit  int
		capped int
	}{
		{limit: 100, capped: 1}, // only 2: 3 is one below, 4's counter is yesterday's
		{limit: 0, capped: 0},   // no cap
	}
	for _, c := range cases {
		m := buildRailMap(accs, nil, c.limit, now)
		if m.Enabled != 4 || m.Capped != c.capped {
			t.Errorf("limit=%d: enabled=%d capped=%d, want 4 %d", c.limit, m.Enabled, m.Capped, c.capped)
		}
	}
}

// TestDashboardFailsOnCorruptDailyLimit checks a stored daily cap that is not
// a number fails the dashboard instead of being read as "no cap".
func TestDashboardFailsOnCorruptDailyLimit(t *testing.T) {
	st := openStore(t)
	if err := st.SetSetting(store.SettingDailyRequestLimit, "abc"); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	h := New(st, nil, nil, nil)
	rec := httptest.NewRecorder()

	h.dashboard(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

// TestKeyCreateRejectsBadBoundAccount checks a bound account that is not an
// existing account id creates no key. Read as "none", it would hand out an
// unbound key the operator believes is bound to one account.
func TestKeyCreateRejectsBadBoundAccount(t *testing.T) {
	for _, bad := range []string{"abc", "-1", "0", "999"} {
		t.Run(bad, func(t *testing.T) {
			st := openStore(t)
			h := New(st, nil, nil, nil)
			rec := httptest.NewRecorder()

			h.keyCreate(rec, postForm("/keys", url.Values{"name": {"bound"}, "bound_account_id": {bad}}))

			if flash := flashOf(t, rec); !strings.HasPrefix(flash, "err|") {
				t.Errorf("flash = %q, want an err flash", flash)
			}
			keys, err := st.ListAPIKeys()
			if err != nil {
				t.Fatalf("ListAPIKeys: %v", err)
			}
			if len(keys) != 0 {
				t.Errorf("keys after the refused create = %+v, want none", keys)
			}
		})
	}
}

// openStore opens a fresh store in a temp dir and closes it when the test ends.
func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	return st
}

// closedStore opens a store in a temp dir and closes it, so every query on it
// fails the way a broken or vanished database does.
func closedStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}
	return st
}

// flashOf returns the flash cookie a response set, as "type|message".
func flashOf(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == "flash" {
			typ, encoded, _ := strings.Cut(c.Value, "|")
			msg, err := base64.RawURLEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatalf("flash cookie %q: %v", c.Value, err)
			}
			return typ + "|" + string(msg)
		}
	}
	t.Fatal("response set no flash cookie")
	return ""
}

// postForm builds a form POST request.
func postForm(path string, form url.Values) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

// TestSettingsAreSavedTogether checks a save whose last setting fails keeps every
// old value and says so: the form's first settings are the security switches,
// which must not change while the panel reports a failure.
func TestSettingsAreSavedTogether(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() {
		if err := st.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	}()
	before := map[string]string{store.SettingEnableWrites: "false", store.SettingPublicFallback: "true", store.SettingLogRetention: "30"}
	for k, v := range before {
		if err := st.SetSetting(k, v); err != nil {
			t.Fatalf("set %s: %v", k, err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	_, err = db.Exec(`CREATE TRIGGER fail_last BEFORE INSERT ON settings WHEN NEW.key = 'tx_id'
		BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	rec := httptest.NewRecorder()

	New(st, nil, nil, nil).settingsSave(rec, postForm("/settings", url.Values{"enable_writes": {"on"}, "log_retention_days": {"7"}}))

	if flash := flashOf(t, rec); !strings.HasPrefix(flash, "err|no setting was saved") {
		t.Errorf("flash = %q, want it to say that no setting was saved", flash)
	}
	after, err := st.AllSettings()
	if err != nil {
		t.Fatalf("AllSettings: %v", err)
	}
	if !maps.Equal(after, before) {
		t.Errorf("settings after the failed save = %v, want %v", after, before)
	}
}

// TestPagesFailOnUnreadableStore checks every page answers 500 when its data
// cannot be read. An empty table on a read error reads as "no accounts" or "no
// keys", and an empty settings form would save its defaults over real values.
func TestPagesFailOnUnreadableStore(t *testing.T) {
	h := New(closedStore(t), nil, nil, nil)
	pages := map[string]http.HandlerFunc{
		"dashboard":  h.dashboard,
		"accounts":   h.accountsPage,
		"keys":       h.keysPage,
		"logs":       h.logsPage,
		"logs table": h.logsTable,
		"query ids":  h.queryIDsPage,
		"settings":   h.settingsPage,
		"setup":      h.setupForm,
		"login":      h.loginForm,
	}
	for name, page := range pages {
		t.Run(name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			page(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			if rec.Code != http.StatusInternalServerError {
				t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
			}
		})
	}
}

// TestLogoutReportsUndeletedSession checks a session the server could not end
// is reported: the row stays valid for anyone holding the token, so a silent
// redirect to the sign-in page would claim a sign-out that did not happen.
func TestLogoutReportsUndeletedSession(t *testing.T) {
	h := New(closedStore(t), nil, nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/logout", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "some-session"})
	rec := httptest.NewRecorder()

	h.logout(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

// TestKeyToggleRejectsUnknownKey checks toggling an id no key has reports an
// error instead of "key updated", and changes no key.
func TestKeyToggleRejectsUnknownKey(t *testing.T) {
	st := openStore(t)
	id, err := st.CreateAPIKey("reader", "k-0001", false, nil)
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	h := New(st, nil, nil, nil)

	if err := h.toggleKey(postForm("/keys/101/toggle", nil), id+100); err == nil {
		t.Fatal("toggleKey on an unknown id returned no error")
	}

	keys, err := st.ListAPIKeys()
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if len(keys) != 1 || !keys[0].Enabled {
		t.Errorf("keys after the refused toggle = %+v, want the one key still enabled", keys)
	}
}
