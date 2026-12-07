package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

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
			return c.Value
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

// TestSettingsSaveReportsStoreError checks a failed write is reported as an
// error, not as "settings saved": an operator who sees "saved" assumes writes
// or the fallback changed when nothing was stored.
func TestSettingsSaveReportsStoreError(t *testing.T) {
	h := New(closedStore(t), nil, nil, nil)
	rec := httptest.NewRecorder()

	h.settingsSave(rec, postForm("/settings", url.Values{"enable_writes": {"on"}, "log_retention_days": {"7"}}))

	flash := flashOf(t, rec)
	if !strings.HasPrefix(flash, "err|") {
		t.Fatalf("flash = %q, want an err flash", flash)
	}
	if !strings.Contains(flash, store.SettingEnableWrites) {
		t.Errorf("flash = %q, want it to name the setting that failed (%s)", flash, store.SettingEnableWrites)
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

	if err := h.toggleKey(id + 100); err == nil {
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
