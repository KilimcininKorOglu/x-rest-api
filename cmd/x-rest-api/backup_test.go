package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// openDB opens the store at path and closes it when the test ends.
func openDB(t *testing.T, path string) *store.Store {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	return st
}

// saveRetention stores the log retention setting in the database at path.
func saveRetention(t *testing.T, path, days string) {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	if err := st.SetSetting(store.SettingLogRetention, days); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}
}

// TestCommandBacksUpAndRestores runs both commands on the DB_PATH database and
// checks the restored database holds what the backup held.
func TestCommandBacksUpAndRestores(t *testing.T) {
	db := filepath.Join(t.TempDir(), "x.db")
	t.Setenv("DB_PATH", db)
	saveRetention(t, db, "5")
	backup := filepath.Join(t.TempDir(), "copy.db")
	var out bytes.Buffer
	if err := command([]string{"backup", backup}, &out); err != nil {
		t.Fatalf("backup: %v", err)
	}
	saveRetention(t, db, "9")
	if err := command([]string{"restore", backup}, &out); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if got, err := openDB(t, db).GetSetting(store.SettingLogRetention, ""); err != nil || got != "5" {
		t.Errorf("restored setting = %q, %v; want 5", got, err)
	}
	if !strings.Contains(out.String(), backup) || !strings.Contains(out.String(), ".before-restore-") {
		t.Errorf("output %q, want the backup path and the replaced database's path", out.String())
	}
}

// TestCommandRefusesUnknownArguments checks a mistyped command does not start
// the server.
func TestCommandRefusesUnknownArguments(t *testing.T) {
	t.Setenv("DB_PATH", filepath.Join(t.TempDir(), "x.db"))
	for _, args := range [][]string{{"bakcup", "a.db"}, {"backup"}, {"restore"}, {"backup", "a.db", "b.db"}, {"--help"}} {
		if err := command(args, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "usage:") {
			t.Errorf("%v: err = %v, want the usage text", args, err)
		}
	}
}

// TestBackupFollowsSetting checks the server's daily backup runs by default and
// stops when the setting is 0.
func TestBackupFollowsSetting(t *testing.T) {
	for setting, want := range map[string]bool{"": true, "0": false} {
		db := filepath.Join(t.TempDir(), "x.db")
		st := openDB(t, db)
		if setting != "" {
			if err := st.SetSetting(store.SettingBackupKeep, setting); err != nil {
				t.Fatalf("SetSetting: %v", err)
			}
		}
		if err := dailyBackup(st, db); err != nil {
			t.Fatalf("dailyBackup: %v", err)
		}
		_, err := os.Stat(filepath.Join(filepath.Dir(db), "backups"))
		if got := err == nil; got != want {
			t.Errorf("setting %q: backup taken = %v (%v), want %v", setting, got, err, want)
		}
	}
}
