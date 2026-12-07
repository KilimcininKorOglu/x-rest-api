package main

import (
	"path/filepath"
	"testing"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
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

// TestNewSessionFailsOnUnreadableSettings checks a settings read failure stops
// startup instead of building a session from empty defaults.
func TestNewSessionFailsOnUnreadableSettings(t *testing.T) {
	sess, err := newSession(closedStore(t))
	if err == nil {
		t.Fatal("newSession on a closed store returned no error")
	}
	if sess != nil {
		t.Errorf("newSession returned a session with the error, want nil")
	}
}

// TestApplyStoredQueryIDsFailsOnUnreadableStore checks a queryId read failure
// stops startup instead of running on the embedded queryIds without notice.
func TestApplyStoredQueryIDsFailsOnUnreadableStore(t *testing.T) {
	sess, err := xapi.NewSession("", "", "", "")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	if err := applyStoredQueryIDs(closedStore(t), sess); err == nil {
		t.Fatal("applyStoredQueryIDs on a closed store returned no error")
	}
}
