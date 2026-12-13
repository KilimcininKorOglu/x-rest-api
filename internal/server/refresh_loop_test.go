package server

import (
	"testing"

	"x-rest-api/internal/store"
)

// TestRefreshQueryIDsIfEnabled checks the hourly loop does nothing while the
// setting is off and runs one refresh once it is on.
func TestRefreshQueryIDsIfEnabled(t *testing.T) {
	st := openPoolStore(t)
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close store: %v", err)
		}
	})
	s := NewServer(st, nil)
	calls := 0
	s.refresh = func() (int, error) {
		calls++
		return 42, nil
	}

	s.refreshQueryIDsIfEnabled()
	if calls != 0 {
		t.Errorf("refresh calls = %d with the setting off, want 0", calls)
	}

	if err := st.SetSetting(store.SettingAutoRefreshQueryIDs, "true"); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	s.refreshQueryIDsIfEnabled()
	if calls != 1 {
		t.Errorf("refresh calls = %d with the setting on, want 1", calls)
	}
}
