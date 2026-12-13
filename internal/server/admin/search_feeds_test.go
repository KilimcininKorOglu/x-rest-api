package admin

import (
	"net/http/httptest"
	"net/url"
	"testing"

	"x-rest-api/internal/store"
)

// TestSettingsSaveStoresSearchFeeds checks the Settings form saves the search
// feed opt-in, and that an unticked box stores false.
func TestSettingsSaveStoresSearchFeeds(t *testing.T) {
	for _, on := range []bool{false, true} {
		t.Run(map[bool]string{false: "off", true: "on"}[on], func(t *testing.T) {
			st := openStore(t)
			form := url.Values{}
			if on {
				form.Set("enable_search_feeds", "on")
			}
			rec := httptest.NewRecorder()

			New(st, nil, nil, nil).settingsSave(rec, postForm("/settings", form))

			got, err := st.GetSetting(store.SettingEnableSearchFeeds, "")
			if err != nil {
				t.Fatalf("GetSetting: %v", err)
			}
			want := "false"
			if on {
				want = "true"
			}
			if got != want {
				t.Errorf("enable_search_feeds = %q, want %q", got, want)
			}
		})
	}
}

// TestSettingsShowSearchFeeds checks the form shows the opt-in off until it is
// enabled.
func TestSettingsShowSearchFeeds(t *testing.T) {
	st := openStore(t)
	h := New(st, nil, nil, nil)

	data, err := h.settingsData()
	if err != nil {
		t.Fatalf("settingsData: %v", err)
	}
	if got := data["SearchFeeds"]; got != false {
		t.Errorf("SearchFeeds = %v, want false by default", got)
	}

	if err := st.SetSetting(store.SettingEnableSearchFeeds, "true"); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	data, err = h.settingsData()
	if err != nil {
		t.Fatalf("settingsData: %v", err)
	}
	if got := data["SearchFeeds"]; got != true {
		t.Errorf("SearchFeeds = %v, want true once enabled", got)
	}
}
