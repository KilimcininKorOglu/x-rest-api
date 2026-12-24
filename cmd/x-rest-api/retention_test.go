package main

import (
	"bytes"
	"context"
	"database/sql"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"x-rest-api/internal/store"
)

// withRawDB runs fn on the database file at path without the store, to write and
// read rows the store has no method for.
func withRawDB(t *testing.T, path string, fn func(*sql.DB) error) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if err := fn(db); err != nil {
		t.Errorf("raw database: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close raw database: %v", err)
	}
}

// addLogAt writes a request log row for path with the time stamp ts.
func addLogAt(t *testing.T, db, path, ts string) {
	t.Helper()
	withRawDB(t, db, func(d *sql.DB) error {
		_, err := d.Exec(`INSERT INTO request_logs(ts, method, path, status, duration_ms) VALUES(?, 'GET', ?, 200, 1)`, ts, path)
		return err
	})
}

// loggedPaths returns the paths of the request log, oldest row first.
func loggedPaths(t *testing.T, st *store.Store) []string {
	t.Helper()
	logs, err := st.ListLogs(store.LogFilter{})
	if err != nil {
		t.Fatalf("ListLogs: %v", err)
	}
	var paths []string
	for _, l := range logs {
		paths = append(paths, l.Path)
	}
	slices.Reverse(paths)
	return paths
}

// runRetention runs retentionLoop for d of the test's fake clock, which starts
// at 2000-01-01 00:00 UTC, calls check, and then ends the loop. A loop that
// ignores the cancelled context fails the test as a deadlock.
func runRetention(t *testing.T, st *store.Store, d time.Duration, check func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	go retentionLoop(ctx, st)
	time.Sleep(d)
	synctest.Wait()
	check()
	cancel()
}

// TestRetentionDeletesOnlyOldLogs checks the loop deletes a log once it is older
// than the days in the setting, keeps a younger one until its time comes, and
// keeps everything when the setting is 0 or unset.
func TestRetentionDeletesOnlyOldLogs(t *testing.T) {
	cases := []struct {
		name, days string
		after      time.Duration
		want       []string
	}{
		{"old log goes", "2", 90 * time.Minute, []string{"/v1/recent"}},
		{"a later pass takes the next one", "2", 25*time.Hour + time.Minute, nil},
		{"off", "0", 25 * time.Hour, []string{"/v1/old", "/v1/recent"}},
		{"unset", "", 25 * time.Hour, []string{"/v1/old", "/v1/recent"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			db := filepath.Join(t.TempDir(), "t.db")
			saveRetention(t, db, c.days)
			addLogAt(t, db, "/v1/old", "1999-12-20 00:00:00")
			addLogAt(t, db, "/v1/recent", "1999-12-31 00:00:00")
			synctest.Test(t, func(t *testing.T) {
				st := openDB(t, db)
				runRetention(t, st, c.after, func() {
					if got := loggedPaths(t, st); !slices.Equal(got, c.want) {
						t.Errorf("logs after %v = %v, want %v", c.after, got, c.want)
					}
				})
			})
		})
	}
}

// TestRetentionReportsABadSetting checks a stored retention that is not a whole
// number of 0 or more is named in the log and deletes nothing, while the pass
// still removes expired locks.
func TestRetentionReportsABadSetting(t *testing.T) {
	for _, days := range []string{"abc", "-2"} {
		t.Run(days, func(t *testing.T) {
			db := filepath.Join(t.TempDir(), "t.db")
			saveRetention(t, db, days)
			addLogAt(t, db, "/v1/old", "1999-12-20 00:00:00")
			var buf bytes.Buffer
			out := log.Writer()
			log.SetOutput(&buf)
			defer log.SetOutput(out)
			synctest.Test(t, func(t *testing.T) {
				st := openDB(t, db)
				id, err := st.CreateAccount("alice", "at-0001", "ct0-0001", true)
				if err != nil {
					t.Fatalf("CreateAccount: %v", err)
				}
				if err := st.LockAccountOp(id, "UserTweets", time.Now().Add(time.Minute)); err != nil {
					t.Fatalf("LockAccountOp: %v", err)
				}
				runRetention(t, st, 90*time.Minute, func() {
					if got := loggedPaths(t, st); !slices.Equal(got, []string{"/v1/old"}) {
						t.Errorf("logs = %v, want the old one kept", got)
					}
				})
			})
			if !strings.Contains(buf.String(), store.SettingLogRetention) {
				t.Errorf("log = %q, want it to name %s", buf.String(), store.SettingLogRetention)
			}
			withRawDB(t, db, func(d *sql.DB) error {
				var n int
				err := d.QueryRow(`SELECT COUNT(*) FROM account_locks`).Scan(&n)
				if n != 0 {
					t.Errorf("%d lock rows, want the expired one gone", n)
				}
				return err
			})
		})
	}
}

// TestRetentionPurgesExpiredLocks checks the loop removes the row of a lock that
// ended and keeps one that still holds.
func TestRetentionPurgesExpiredLocks(t *testing.T) {
	db := filepath.Join(t.TempDir(), "t.db")
	synctest.Test(t, func(t *testing.T) {
		st := openDB(t, db)
		id, err := st.CreateAccount("alice", "at-0001", "ct0-0001", true)
		if err != nil {
			t.Fatalf("CreateAccount: %v", err)
		}
		for op, d := range map[string]time.Duration{"SearchTimeline": 15 * time.Minute, "UserTweets": 24 * time.Hour} {
			if err := st.LockAccountOp(id, op, time.Now().Add(d)); err != nil {
				t.Fatalf("LockAccountOp: %v", err)
			}
		}
		runRetention(t, st, 90*time.Minute, func() {})
	})
	withRawDB(t, db, func(d *sql.DB) error {
		var ops string
		err := d.QueryRow(`SELECT group_concat(op) FROM account_locks`).Scan(&ops)
		if ops != "UserTweets" {
			t.Errorf("lock rows = %q, want only UserTweets", ops)
		}
		return err
	})
}
