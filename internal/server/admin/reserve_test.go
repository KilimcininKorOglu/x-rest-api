package admin

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// storedReserve returns the stored reserve setting ("" when unset).
func storedReserve(t *testing.T, st *store.Store) string {
	t.Helper()
	got, err := st.GetSetting(store.SettingRateLimitReserve, "")
	if err != nil {
		t.Fatalf("GetSetting: %v", err)
	}
	return got
}

// TestSettingsSaveStoresReserve checks the Settings form saves the reserve
// percent as entered, 0 included.
func TestSettingsSaveStoresReserve(t *testing.T) {
	for _, v := range []string{"0", "25", "99"} {
		t.Run(v, func(t *testing.T) {
			st := openStore(t)
			rec := httptest.NewRecorder()

			New(st, nil, nil, nil).settingsSave(rec, postForm("/settings", url.Values{"rate_limit_reserve_pct": {v}}))

			if flash := flashOf(t, rec); !strings.HasPrefix(flash, "ok|") {
				t.Errorf("flash = %q, want an ok flash", flash)
			}
			if got := storedReserve(t, st); got != v {
				t.Errorf("reserve = %q, want %q", got, v)
			}
		})
	}
}

// TestSettingsSaveRejectsBadReserve checks a reserve outside 0 to 99 or not a
// whole number saves nothing: at 100 every reply would lock the account.
func TestSettingsSaveRejectsBadReserve(t *testing.T) {
	for _, bad := range []string{"100", "250", "-1", "abc", "1.5"} {
		t.Run(bad, func(t *testing.T) {
			st := openStore(t)
			if err := st.SetSetting(store.SettingRateLimitReserve, "20"); err != nil {
				t.Fatalf("SetSetting: %v", err)
			}
			rec := httptest.NewRecorder()

			New(st, nil, nil, nil).settingsSave(rec, postForm("/settings", url.Values{"rate_limit_reserve_pct": {bad}}))

			if flash := flashOf(t, rec); !strings.HasPrefix(flash, "err|") {
				t.Errorf("flash = %q, want an err flash", flash)
			}
			if got := storedReserve(t, st); got != "20" {
				t.Errorf("reserve = %q after the refused save, want 20", got)
			}
		})
	}
}

// TestSettingsShowReserve checks the form shows the reserve in force: 10 when
// unset (the default rotation applies), else the stored value, 0 included.
func TestSettingsShowReserve(t *testing.T) {
	for stored, want := range map[string]string{"": "10", "0": "0", "30": "30"} {
		t.Run(want, func(t *testing.T) {
			st := openStore(t)
			if stored != "" {
				if err := st.SetSetting(store.SettingRateLimitReserve, stored); err != nil {
					t.Fatalf("SetSetting: %v", err)
				}
			}
			data, err := New(st, nil, nil, nil).settingsData()
			if err != nil {
				t.Fatalf("settingsData: %v", err)
			}
			if got := data["Reserve"]; got != want {
				t.Errorf("Reserve = %v, want %s", got, want)
			}
		})
	}
}
