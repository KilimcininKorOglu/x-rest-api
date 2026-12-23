package admin

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// storedBackupKeep returns the stored number of backups ("" when unset).
func storedBackupKeep(t *testing.T, st *store.Store) string {
	t.Helper()
	got, err := st.GetSetting(store.SettingBackupKeep, "")
	if err != nil {
		t.Fatalf("GetSetting: %v", err)
	}
	return got
}

// TestSettingsSaveStoresBackupKeep checks the form saves the number as entered,
// and that an empty field means the default: read as 0 it would turn the
// backups off without a word.
func TestSettingsSaveStoresBackupKeep(t *testing.T) {
	for entered, want := range map[string]string{"0": "0", "30": "30", "": "7"} {
		st := openStore(t)
		rec := httptest.NewRecorder()
		New(st, nil, nil, nil).settingsSave(rec, postForm("/settings", url.Values{"backup_keep": {entered}}))
		if flash := flashOf(t, rec); !strings.HasPrefix(flash, "ok|") {
			t.Errorf("%q: flash = %q, want an ok flash", entered, flash)
		}
		if got := storedBackupKeep(t, st); got != want {
			t.Errorf("%q: backup_keep = %q, want %q", entered, got, want)
		}
	}
}

// TestSettingsSaveRejectsBadBackupKeep checks a bad number saves nothing.
func TestSettingsSaveRejectsBadBackupKeep(t *testing.T) {
	for _, bad := range []string{"-1", "abc", "1.5", "99999999999999999999"} {
		st := openStore(t)
		if err := st.SetSetting(store.SettingBackupKeep, "3"); err != nil {
			t.Fatalf("SetSetting: %v", err)
		}
		rec := httptest.NewRecorder()
		New(st, nil, nil, nil).settingsSave(rec, postForm("/settings", url.Values{"backup_keep": {bad}}))
		if flash := flashOf(t, rec); !strings.HasPrefix(flash, "err|") {
			t.Errorf("%q: flash = %q, want an err flash", bad, flash)
		}
		if got := storedBackupKeep(t, st); got != "3" {
			t.Errorf("%q: backup_keep = %q after the refused save, want 3", bad, got)
		}
	}
}

// TestSettingsShowBackupKeep checks the page shows the number in force.
func TestSettingsShowBackupKeep(t *testing.T) {
	for stored, want := range map[string]string{"": "7", "0": "0", "30": "30"} {
		st := openStore(t)
		if stored != "" {
			if err := st.SetSetting(store.SettingBackupKeep, stored); err != nil {
				t.Fatalf("SetSetting: %v", err)
			}
		}
		rec := httptest.NewRecorder()
		New(st, nil, nil, nil).settingsPage(rec, httptest.NewRequest("GET", "/admin/settings", nil))
		if field := `name="backup_keep" min="0" inputmode="numeric" value="` + want + `"`; !strings.Contains(rec.Body.String(), field) {
			t.Errorf("stored %q: the page has no field %s", stored, field)
		}
	}
}
