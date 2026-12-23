package store

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// openAt opens the store at path and closes it when the test ends.
func openAt(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("close %s: %v", path, err)
		}
	})
	return s
}

// addAccount stores an account named label.
func addAccount(t *testing.T, s *Store, label string) {
	t.Helper()
	if _, err := s.CreateAccount(label, "token-"+label, "ct0-"+label, true); err != nil {
		t.Fatalf("create %s: %v", label, err)
	}
}

// wantLabels checks which accounts the database at path holds.
func wantLabels(t *testing.T, path string, want ...string) {
	t.Helper()
	accounts, err := openAt(t, path).ListAccounts()
	if err != nil {
		t.Fatalf("list accounts of %s: %v", path, err)
	}
	var got []string
	for _, a := range accounts {
		got = append(got, a.Label)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s holds accounts %v, want %v", filepath.Base(path), got, want)
	}
}

// readFile returns the content of path.
func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return b
}

// writeFile creates path with content.
func writeFile(t *testing.T, path string, content []byte) {
	t.Helper()
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// fileNames lists dir, sorted.
func fileNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("list %s: %v", dir, err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// TestBackupHoldsRowsOfARunningServer checks a backup taken while the server
// has the database open holds rows that are still only in the WAL file, and
// that nobody else can read it: it carries cookies and API keys.
func TestBackupHoldsRowsOfARunningServer(t *testing.T) {
	db := filepath.Join(t.TempDir(), "live.db")
	addAccount(t, openAt(t, db), "alice")
	dest := filepath.Join(t.TempDir(), "new", "copy.db")

	if err := Backup(db, dest); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatalf("stat backup: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("backup mode %v, want 0600", info.Mode().Perm())
	}
	if names := fileNames(t, filepath.Dir(dest)); !slices.Equal(names, []string{"copy.db"}) {
		t.Errorf("backup directory holds %v, want only copy.db", names)
	}
	wantLabels(t, dest, "alice")
}

// TestBackupKeepsExistingFile checks a backup never replaces a file.
func TestBackupKeepsExistingFile(t *testing.T) {
	db := filepath.Join(t.TempDir(), "live.db")
	addAccount(t, openAt(t, db), "alice")
	dest := filepath.Join(t.TempDir(), "mine.db")
	writeFile(t, dest, []byte("mine"))

	if err := Backup(db, dest); err == nil {
		t.Error("Backup over an existing file returned no error")
	}
	if got := readFile(t, dest); string(got) != "mine" {
		t.Errorf("existing file now holds %d bytes, want it unchanged", len(got))
	}
}

// TestBackupRefusesMissingDatabase checks a wrong DB_PATH is an error and does
// not leave an empty database behind.
func TestBackupRefusesMissingDatabase(t *testing.T) {
	dir := t.TempDir()
	if err := Backup(filepath.Join(dir, "missing.db"), filepath.Join(dir, "copy.db")); err == nil {
		t.Error("Backup of a missing database returned no error")
	}
	if names := fileNames(t, dir); len(names) != 0 {
		t.Errorf("files %v were created, want none", names)
	}
}

// TestDailyBackupRotates checks one backup a day is taken, the newest ones are
// kept, and a file the operator put in the directory stays.
func TestDailyBackupRotates(t *testing.T) {
	db := filepath.Join(t.TempDir(), "live.db")
	addAccount(t, openAt(t, db), "alice")
	dir := filepath.Join(filepath.Dir(db), "backups")
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	for _, step := range []struct {
		after time.Duration
		want  []string
	}{
		{0, []string{"x-rest-api-20260101-100000.db"}},
		{23 * time.Hour, []string{"x-rest-api-20260101-100000.db"}},
		{24 * time.Hour, []string{"x-rest-api-20260101-100000.db", "x-rest-api-20260102-100000.db"}},
		{48 * time.Hour, []string{"x-rest-api-20260102-100000.db", "x-rest-api-20260103-100000.db"}},
	} {
		if _, err := BackupDaily(db, 2, start.Add(step.after)); err != nil {
			t.Fatalf("after %v: %v", step.after, err)
		}
		if step.after == 0 {
			writeFile(t, filepath.Join(dir, "manual.db"), []byte("mine"))
		}
		want := append([]string{"manual.db"}, step.want...)
		if got := fileNames(t, dir); !slices.Equal(got, want) {
			t.Fatalf("after %v: files %v, want %v", step.after, got, want)
		}
	}
	wantLabels(t, filepath.Join(dir, "x-rest-api-20260103-100000.db"), "alice")
}

// TestDailyBackupOff checks 0 kept backups writes nothing.
func TestDailyBackupOff(t *testing.T) {
	db := filepath.Join(t.TempDir(), "live.db")
	openAt(t, db)
	if path, err := BackupDaily(db, 0, time.Now()); err != nil || path != "" {
		t.Errorf("BackupDaily = %q, %v; want no backup", path, err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(db), "backups")); !os.IsNotExist(err) {
		t.Errorf("stat backups: %v, want no directory", err)
	}
}

// TestDailyBackupFailureKeepsOldOnes checks a database that cannot be backed up
// does not push out the good backups.
func TestDailyBackupFailureKeepsOldOnes(t *testing.T) {
	db := filepath.Join(t.TempDir(), "live.db")
	writeFile(t, db, bytes.Repeat([]byte("not a database "), 100))
	dir := filepath.Join(filepath.Dir(db), "backups")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	old := []string{"x-rest-api-20260101-100000.db", "x-rest-api-20260102-100000.db"}
	for _, name := range old {
		writeFile(t, filepath.Join(dir, name), []byte("good"))
	}
	if _, err := BackupDaily(db, 1, time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)); err == nil {
		t.Error("BackupDaily of a corrupt database returned no error")
	}
	if got := fileNames(t, dir); !slices.Equal(got, old) {
		t.Errorf("files %v, want %v", got, old)
	}
}

// TestRestoreBringsBackRows restores over the files a killed server leaves: a
// database whose latest rows are only in its WAL file. The restored database
// must hold the backup's rows and none from that WAL, and the replaced
// database must stay complete under its new name.
func TestRestoreBringsBackRows(t *testing.T) {
	live := filepath.Join(t.TempDir(), "live.db")
	s := openAt(t, live)
	addAccount(t, s, "alice")
	backup := filepath.Join(t.TempDir(), "copy.db")
	if err := Backup(live, backup); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	addAccount(t, s, "bob")
	db := filepath.Join(t.TempDir(), "x.db")
	for _, suffix := range []string{"", "-wal"} {
		writeFile(t, db+suffix, readFile(t, live+suffix))
	}

	aside, err := Restore(db, backup, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if want := db + ".before-restore-20260102-030405"; aside != want {
		t.Fatalf("replaced database at %q, want %q", aside, want)
	}
	wantLabels(t, db, "alice")
	wantLabels(t, aside, "alice", "bob")
	wantLabels(t, backup, "alice")
}

// TestRestoreWithoutDatabase checks a restore onto an empty data directory,
// the case after a lost disk.
func TestRestoreWithoutDatabase(t *testing.T) {
	live := filepath.Join(t.TempDir(), "live.db")
	addAccount(t, openAt(t, live), "alice")
	backup := filepath.Join(t.TempDir(), "copy.db")
	if err := Backup(live, backup); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	db := filepath.Join(t.TempDir(), "data", "x.db")
	if aside, err := Restore(db, backup, time.Now()); err != nil || aside != "" {
		t.Fatalf("Restore = %q, %v; want no replaced database", aside, err)
	}
	wantLabels(t, db, "alice")
}

// TestRestoreRefusesBadBackup checks a file that is no backup of this service
// leaves the current database byte for byte as it was.
func TestRestoreRefusesBadBackup(t *testing.T) {
	src := t.TempDir()
	garbage := filepath.Join(src, "garbage.db")
	writeFile(t, garbage, bytes.Repeat([]byte("not a database "), 100))
	other := filepath.Join(src, "other.db")
	conn, err := sql.Open("sqlite", other)
	if err != nil {
		t.Fatalf("open other: %v", err)
	}
	if _, err := conn.Exec(`CREATE TABLE notes(id INTEGER)`); err != nil {
		t.Fatalf("create table: %v", err)
	}
	if err := conn.Close(); err != nil {
		t.Fatalf("close other: %v", err)
	}

	dir := t.TempDir()
	db := filepath.Join(dir, "x.db")
	writeFile(t, db, []byte("current"))
	for _, bad := range []string{garbage, other, filepath.Join(src, "missing.db")} {
		if _, err := Restore(db, bad, time.Now()); err == nil {
			t.Errorf("%s: Restore returned no error", filepath.Base(bad))
		}
		if got := readFile(t, db); string(got) != "current" {
			t.Errorf("%s: the database changed", filepath.Base(bad))
		}
		if names := fileNames(t, dir); !slices.Equal(names, []string{"x.db"}) {
			t.Errorf("%s: directory holds %v, want only x.db", filepath.Base(bad), names)
		}
	}
}

// TestRestoreRefusesRunningServer checks a database another connection holds
// open is not replaced: the server would go on writing to the old file.
func TestRestoreRefusesRunningServer(t *testing.T) {
	db := filepath.Join(t.TempDir(), "live.db")
	s := openAt(t, db)
	addAccount(t, s, "alice")
	backup := filepath.Join(t.TempDir(), "copy.db")
	if err := Backup(db, backup); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	addAccount(t, s, "bob")
	before := readFile(t, db)

	if _, err := Restore(db, backup, time.Now()); err == nil {
		t.Error("Restore over an open database returned no error")
	}
	if !bytes.Equal(readFile(t, db), before) {
		t.Error("the open database changed")
	}
	accounts, err := s.ListAccounts()
	if err != nil || len(accounts) != 2 {
		t.Errorf("the running server lists %d accounts, %v; want 2", len(accounts), err)
	}
}

// TestBackupKeep checks the setting reads as 7 when unset and fails for a value
// that is not 0 or a positive whole number, because a silent default would
// hide a corrupt value.
func TestBackupKeep(t *testing.T) {
	for _, c := range []struct {
		stored  string
		want    int
		wantErr bool
	}{{"", 7, false}, {"0", 0, false}, {"30", 30, false}, {"-1", 0, true}, {"abc", 0, true}} {
		s := openTemp(t)
		if c.stored != "" {
			if err := s.SetSetting(SettingBackupKeep, c.stored); err != nil {
				t.Fatalf("SetSetting: %v", err)
			}
		}
		if got, err := s.BackupKeep(); (err != nil) != c.wantErr || got != c.want {
			t.Errorf("%q: BackupKeep = %d, %v; want %d, error %v", c.stored, got, err, c.want, c.wantErr)
		}
	}
}
