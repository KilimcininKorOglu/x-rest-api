package admin

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// storedProfile returns the stored client_profile setting ("" when unset).
func storedProfile(t *testing.T, st *store.Store) string {
	t.Helper()
	got, err := st.GetSetting(store.SettingClientProfile, "")
	if err != nil {
		t.Fatalf("GetSetting: %v", err)
	}
	return got
}

// TestSettingsSaveStoresChromeProfile checks the Settings form saves empty or a
// chrome_ profile name, trimmed.
func TestSettingsSaveStoresChromeProfile(t *testing.T) {
	for in, want := range map[string]string{"": "", "chrome_146": "chrome_146", " chrome_154_PSK ": "chrome_154_PSK"} {
		t.Run(want, func(t *testing.T) {
			st := openStore(t)
			rec := httptest.NewRecorder()

			New(st, nil, nil, nil).settingsSave(rec, postForm("/settings", url.Values{"client_profile": {in}}))

			if flash := flashOf(t, rec); !strings.HasPrefix(flash, "ok|") {
				t.Errorf("flash = %q, want an ok flash", flash)
			}
			if got := storedProfile(t, st); got != want {
				t.Errorf("client_profile = %q, want %q", got, want)
			}
		})
	}
}

// TestSettingsSaveRejectsNonChromeProfile checks a Firefox, Safari or Brave
// profile, or a name tls-client does not know, saves nothing: the User-Agent and
// client hints name Chrome, so another browser's handshake under them would not
// match.
func TestSettingsSaveRejectsNonChromeProfile(t *testing.T) {
	for _, bad := range []string{"firefox_117", "safari_16_0", "brave_146", "chrome_999", "no_such_profile"} {
		t.Run(bad, func(t *testing.T) {
			st := openStore(t)
			if err := st.SetSetting(store.SettingClientProfile, "chrome_146"); err != nil {
				t.Fatalf("SetSetting: %v", err)
			}
			rec := httptest.NewRecorder()

			New(st, nil, nil, nil).settingsSave(rec, postForm("/settings", url.Values{"client_profile": {bad}}))

			if flash := flashOf(t, rec); !strings.HasPrefix(flash, "err|") {
				t.Errorf("flash = %q, want an err flash", flash)
			}
			if got := storedProfile(t, st); got != "chrome_146" {
				t.Errorf("client_profile = %q after the refused save, want chrome_146", got)
			}
		})
	}
}
