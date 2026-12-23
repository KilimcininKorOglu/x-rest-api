package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// TestResetAdminKeepsEverythingElse checks the command removes the admin only,
// tells where to go on, and reports a second run instead of claiming a reset.
func TestResetAdminKeepsEverythingElse(t *testing.T) {
	db := filepath.Join(t.TempDir(), "x.db")
	t.Setenv("DB_PATH", db)
	saveRetention(t, db, "5")
	st := openDB(t, db)
	if _, err := st.CreateAdmin("example_admin", "hash"); err != nil {
		t.Fatalf("CreateAdmin: %v", err)
	}
	accID, err := st.CreateAccount("example_user", "at-0001", "ct0-0001", true)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	if _, err := st.CreateAPIKey("reader", "k-0001", false, &accID); err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}

	var out bytes.Buffer
	if err := command([]string{"reset-admin"}, &out); err != nil {
		t.Fatalf("reset-admin: %v", err)
	}

	if n, err := st.CountAdmins(); err != nil || n != 0 {
		t.Errorf("admins = %d, %v; want 0", n, err)
	}
	if !strings.Contains(out.String(), "/admin/setup") {
		t.Errorf("output %q does not name the setup page", out.String())
	}
	assertKept(t, st)
	if err := command([]string{"reset-admin"}, &out); err == nil {
		t.Error("a reset without an admin reported success")
	}
}

// assertKept checks the setting, the account and the key of the test survived.
func assertKept(t *testing.T, st *store.Store) {
	t.Helper()
	if v, err := st.GetSetting(store.SettingLogRetention, ""); err != nil || v != "5" {
		t.Errorf("setting = %q, %v; want 5", v, err)
	}
	if accs, err := st.ListAccounts(); err != nil || len(accs) != 1 {
		t.Errorf("accounts = %d, %v; want 1", len(accs), err)
	}
	if keys, err := st.ListAPIKeys(); err != nil || len(keys) != 1 || !keys[0].Enabled {
		t.Errorf("keys = %+v, %v; want the enabled key", keys, err)
	}
}

// TestResetAdminNeedsTheDatabase checks a wrong DB_PATH is an error and does
// not create an empty database there.
func TestResetAdminNeedsTheDatabase(t *testing.T) {
	db := filepath.Join(t.TempDir(), "typo.db")
	t.Setenv("DB_PATH", db)
	if err := command([]string{"reset-admin"}, &bytes.Buffer{}); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("err = %v, want file not found", err)
	}
	if _, err := os.Stat(db); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the command left a file at DB_PATH: %v", err)
	}
}
