package store

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	// backupLayout is the time layout of a daily backup's file name (UTC).
	backupLayout = "x-rest-api-20060102-150405.db"
	// backupEvery is the age at which the newest daily backup is too old.
	backupEvery = 24 * time.Hour
)

// Backup writes a consistent copy of the database at dbPath to the new file
// dest. It reads through a connection of its own, so it works while a server
// has the database open and includes the rows still in the WAL file. The copy
// holds plaintext cookies and API keys, so only its owner may read it.
func Backup(dbPath, dest string) error {
	if _, err := os.Lstat(dest); err == nil {
		return fmt.Errorf("backup: %s already exists", dest)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("backup: %w", err)
	}
	tmp, err := snapshot(dbPath, filepath.Dir(dest))
	if err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	if err := moveInto(tmp, dest); err != nil {
		return fmt.Errorf("backup: %w", err)
	}
	return nil
}

// BackupDaily writes a backup into the directory "backups" beside the database
// when the newest one there is a day old, then deletes all but the newest keep.
// It returns the new backup's path, or "" when none was due. A keep of 0 turns
// daily backups off. Files with another name are never counted or deleted.
func BackupDaily(dbPath string, keep int, now time.Time) (string, error) {
	if keep <= 0 {
		return "", nil
	}
	dir := filepath.Join(filepath.Dir(dbPath), "backups")
	names, newest, err := dailyBackups(dir)
	if err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	if now.Sub(newest) < backupEvery {
		return "", nil
	}
	name := now.UTC().Format(backupLayout)
	if err := Backup(dbPath, filepath.Join(dir, name)); err != nil {
		return "", err
	}
	names = append(names, name)
	for _, old := range names[:max(0, len(names)-keep)] {
		if err := os.Remove(filepath.Join(dir, old)); err != nil {
			return "", fmt.Errorf("backup: delete an old backup: %w", err)
		}
	}
	return filepath.Join(dir, name), nil
}

// dailyBackups lists the daily backups in dir, oldest first, with the time of
// the newest. A missing directory holds none.
func dailyBackups(dir string) (names []string, newest time.Time, err error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	for _, e := range entries { // sorted by name, so by time
		at, err := time.Parse(backupLayout, e.Name())
		if err != nil {
			continue // not a daily backup
		}
		names, newest = append(names, e.Name()), at
	}
	return names, newest, nil
}

// Restore replaces the database at dbPath with the backup src. It checks the
// backup first and refuses while a server has the database open. The replaced
// database is renamed, not deleted; Restore returns its new path, or "" when
// there was none.
func Restore(dbPath, src string, now time.Time) (string, error) {
	tmp, err := snapshot(src, filepath.Dir(dbPath))
	if err != nil {
		return "", fmt.Errorf("restore: %w", err)
	}
	aside, err := setAside(dbPath, now)
	if err != nil {
		return "", fmt.Errorf("restore: %w", errors.Join(err, os.Remove(tmp)))
	}
	if err := moveInto(tmp, dbPath); err != nil {
		return "", fmt.Errorf("restore: %w (the previous database is at %s)", err, aside)
	}
	return aside, nil
}

// setAside renames the database at dbPath and its WAL files, so SQLite cannot
// apply the old WAL to the database that takes its place.
func setAside(dbPath string, now time.Time) (string, error) {
	if _, err := os.Stat(dbPath); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	if err := checkUnused(dbPath); err != nil {
		return "", err
	}
	aside := dbPath + ".before-restore-" + now.UTC().Format("20060102-150405")
	for _, suffix := range []string{"-wal", "-shm", ""} {
		err := os.Rename(dbPath+suffix, aside+suffix)
		if err != nil && (suffix == "" || !errors.Is(err, fs.ErrNotExist)) {
			return "", err
		}
	}
	return aside, nil
}

// checkUnused fails when another connection has the database open. Any other
// error passes: a corrupt database is what a restore is for.
func checkUnused(dbPath string) (err error) {
	db, err := sql.Open("sqlite", dbPath+"?_pragma=locking_mode(EXCLUSIVE)")
	if err != nil {
		return err
	}
	defer closeJoin(db, &err)
	_, err = db.Exec(`BEGIN EXCLUSIVE; ROLLBACK`)
	var serr *sqlite.Error
	if errors.As(err, &serr) && serr.Code()&0xff == sqlite3.SQLITE_BUSY {
		return fmt.Errorf("%s is in use; stop the server first: %w", dbPath, err)
	}
	return nil
}

// snapshot copies the database at src into a new temporary file in dir, which
// it creates when missing, and checks the copy. The caller moves or deletes it.
func snapshot(src, dir string) (path string, err error) {
	// Opening a missing file would create an empty database.
	if _, err := os.Stat(src); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".x-rest-api-*.tmp") // mode 0600
	if err != nil {
		return "", err
	}
	path = tmp.Name()
	err = tmp.Close()
	if err == nil {
		err = vacuumInto(src, path)
	}
	if err == nil {
		err = checkBackup(path)
	}
	if err != nil {
		return "", errors.Join(err, os.Remove(path))
	}
	return path, nil
}

// vacuumInto fills the empty file dest with a consistent copy of src.
func vacuumInto(src, dest string) (err error) {
	db, err := sql.Open("sqlite", src+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer closeJoin(db, &err)
	if _, err := db.Exec(`VACUUM INTO ?`, dest); err != nil {
		return fmt.Errorf("copy %s: %w", src, err)
	}
	return nil
}

// checkBackup fails when the database at path is damaged or is not a database
// of this service.
func checkBackup(path string) (err error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer closeJoin(db, &err)
	var result string
	if err := db.QueryRow(`PRAGMA integrity_check(1)`).Scan(&result); err != nil {
		return fmt.Errorf("integrity check: %w", err)
	}
	if result != "ok" {
		return fmt.Errorf("integrity check: %s", result)
	}
	var tables int
	err = db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'
		AND name IN ('accounts', 'admin_users', 'api_keys', 'settings')`).Scan(&tables)
	if err != nil {
		return fmt.Errorf("read tables: %w", err)
	}
	if tables != 4 {
		return errors.New("not an x-rest-api database")
	}
	return nil
}

// moveInto flushes the temporary file tmp to disk and renames it to dest, so a
// crash leaves either no dest or a whole one.
func moveInto(tmp, dest string) error {
	if err := syncPath(tmp); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	if err := os.Rename(tmp, dest); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return syncPath(filepath.Dir(dest))
}

// syncPath flushes a file or a directory to disk.
func syncPath(path string) (err error) {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer closeJoin(f, &err)
	return f.Sync()
}
