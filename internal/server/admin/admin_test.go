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

// TestSettingsSaveReportsStoreError checks a failed write is reported as an
// error, not as "settings saved": an operator who sees "saved" assumes writes
// or the fallback changed when nothing was stored.
func TestSettingsSaveReportsStoreError(t *testing.T) {
	h := New(closedStore(t), nil, nil, nil)
	form := url.Values{"enable_writes": {"on"}, "log_retention_days": {"7"}}
	req := httptest.NewRequest(http.MethodPost, "/settings", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()

	h.settingsSave(rec, req)

	flash := flashOf(t, rec)
	if !strings.HasPrefix(flash, "err|") {
		t.Fatalf("flash = %q, want an err flash", flash)
	}
	if !strings.Contains(flash, store.SettingEnableWrites) {
		t.Errorf("flash = %q, want it to name the setting that failed (%s)", flash, store.SettingEnableWrites)
	}
}
