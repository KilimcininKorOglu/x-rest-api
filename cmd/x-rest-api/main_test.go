package main

import (
	"path/filepath"
	"strings"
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

// TestHomeAccountCarriesProxy checks the account that loads the x.com home
// page comes with its own proxy, so the page leaves through the same address
// as the account's API calls.
func TestHomeAccountCarriesProxy(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	const proxy = "http://proxy.example.com:8080"
	if _, err := st.CreateAccountVia("alice", "at", "ct", proxy, true); err != nil {
		t.Fatalf("CreateAccountVia: %v", err)
	}
	a, err := homeAccount(st)()
	if err != nil {
		t.Fatalf("homeAccount: %v", err)
	}
	if a.Proxy != proxy {
		t.Errorf("home account proxy = %q, want %q", a.Proxy, proxy)
	}
}

// TestHomeAccountHidesTheDatabaseText checks an account that cannot be read is
// an error without the database's words, because the panel shows the page-load
// error it becomes part of.
func TestHomeAccountHidesTheDatabaseText(t *testing.T) {
	_, err := homeAccount(closedStore(t))()
	if err == nil || strings.Contains(err.Error(), "sql") {
		t.Errorf("homeAccount = %v, want an error without the database's text", err)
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
