package admin

import (
	"net/http/httptest"
	"net/url"
	"testing"

	"x-rest-api/internal/store"
)

// TestSettingsSaveStoresAutoRefreshQueryIDs checks the Settings form saves the
// hourly query-id refresh opt-in, and that an unticked box stores false.
func TestSettingsSaveStoresAutoRefreshQueryIDs(t *testing.T) {
	for _, on := range []bool{false, true} {
		t.Run(map[bool]string{false: "off", true: "on"}[on], func(t *testing.T) {
			st := openStore(t)
			form := url.Values{}
			if on {
				form.Set("auto_refresh_query_ids", "on")
			}
			rec := httptest.NewRecorder()

			New(st, nil, nil, nil).settingsSave(rec, postForm("/settings", form))

			got, err := st.GetSetting(store.SettingAutoRefreshQueryIDs, "")
			if err != nil {
				t.Fatalf("GetSetting: %v", err)
			}
			want := "false"
			if on {
				want = "true"
			}
			if got != want {
				t.Errorf("auto_refresh_query_ids = %q, want %q", got, want)
			}
		})
	}
}

// TestSettingsShowAutoRefreshQueryIDs checks the form shows the opt-in off
// until it is enabled.
func TestSettingsShowAutoRefreshQueryIDs(t *testing.T) {
	st := openStore(t)
	h := New(st, nil, nil, nil)

	data, err := h.settingsData()
	if err != nil {
		t.Fatalf("settingsData: %v", err)
	}
	if got := data["AutoRefreshQueryIDs"]; got != false {
		t.Errorf("AutoRefreshQueryIDs = %v, want false by default", got)
	}

	if err := st.SetSetting(store.SettingAutoRefreshQueryIDs, "true"); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	data, err = h.settingsData()
	if err != nil {
		t.Fatalf("settingsData: %v", err)
	}
	if got := data["AutoRefreshQueryIDs"]; got != true {
		t.Errorf("AutoRefreshQueryIDs = %v, want true once enabled", got)
	}
}
