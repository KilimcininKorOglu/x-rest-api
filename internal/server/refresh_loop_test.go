package server

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"x-rest-api/internal/store"
)

// TestQueryIDRefreshLoopRunsHourly checks the loop refreshes at startup and then
// every hour, tries again an hour after a failure, follows the setting without a
// restart, and stops with its context. The clock is the test's fake one.
func TestQueryIDRefreshLoopRunsHourly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := openPoolStore(t)
		t.Cleanup(func() {
			if err := st.Close(); err != nil {
				t.Errorf("close store: %v", err)
			}
		})
		turn := func(on string) {
			if err := st.SetSetting(store.SettingAutoRefreshQueryIDs, on); err != nil {
				t.Fatalf("SetSetting: %v", err)
			}
		}
		s := NewServer(st, nil)
		start := time.Now()
		var hours []float64
		s.refresh = func() (int, error) {
			hours = append(hours, time.Since(start).Hours())
			if len(hours) == 1 {
				return 0, errors.New("x.com timed out")
			}
			return 42, nil
		}
		ctx, cancel := context.WithCancel(t.Context())
		after := func(d time.Duration, want ...float64) {
			t.Helper()
			time.Sleep(d)
			synctest.Wait()
			if !slices.Equal(hours, want) {
				t.Errorf("refreshes at hours %v, want %v", hours, want)
			}
		}

		turn("true")
		go s.RunQueryIDRefreshLoop(ctx)
		after(150*time.Minute, 0, 1, 2)
		turn("false")
		after(2*time.Hour, 0, 1, 2)
		turn("true")
		after(time.Hour, 0, 1, 2, 5)
		cancel()
		after(3*time.Hour, 0, 1, 2, 5)
	})
}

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
