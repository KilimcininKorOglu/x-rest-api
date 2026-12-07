package store

import (
	"testing"
	"time"
)

// insertLogAt writes a log row with an explicit timestamp. InsertLog lets the
// database stamp the row, so rows in the past need a direct insert.
func insertLogAt(t *testing.T, s *Store, ts time.Time, status int) {
	t.Helper()
	if _, err := s.db.Exec(
		`INSERT INTO request_logs(ts, method, path, status, duration_ms) VALUES(?, 'GET', '/v1/x', ?, 1)`,
		sqliteStamp(ts), status); err != nil {
		t.Fatalf("insert log: %v", err)
	}
}

// TestDeleteLogsOlderThanKeepsTheWindow checks a retention of one day deletes
// rows older than a day and keeps every row inside it, including ones from
// the same calendar day as the cutoff.
func TestDeleteLogsOlderThanKeepsTheWindow(t *testing.T) {
	s := openTemp(t)
	now := time.Now().UTC()
	insertLogAt(t, s, now, 200)                    // keep
	insertLogAt(t, s, now.Add(-23*time.Hour), 200) // keep
	insertLogAt(t, s, now.Add(-25*time.Hour), 200) // delete
	insertLogAt(t, s, now.Add(-72*time.Hour), 200) // delete

	deleted, err := s.DeleteLogsOlderThan(1)
	if err != nil {
		t.Fatalf("delete: %v", err)
	}
	left, err := s.CountLogs()
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if deleted != 2 || left != 2 {
		t.Errorf("deleted %d, left %d; want 2 deleted, 2 left", deleted, left)
	}
}

// TestCountServerErrorsSince checks the dashboard's failure count takes only
// 5xx answers inside the window: a 5xx before it, and 4xx or 2xx answers in
// it, are not failures of the service in that window.
func TestCountServerErrorsSince(t *testing.T) {
	s := openTemp(t)
	now := time.Now().UTC()
	since := now.Add(-24 * time.Hour)
	insertLogAt(t, s, now, 503)                    // counts
	insertLogAt(t, s, now.Add(-23*time.Hour), 500) // counts
	insertLogAt(t, s, since, 502)                  // counts: the window is inclusive
	insertLogAt(t, s, now.Add(-25*time.Hour), 502) // before the window
	insertLogAt(t, s, now, 404)                    // caller mistake
	insertLogAt(t, s, now, 429)                    // upstream rate limit passed through as 4xx
	insertLogAt(t, s, now.Add(-time.Minute), 200)  // success
	insertLogAt(t, s, now.Add(-48*time.Hour), 500) // long before the window

	got, err := s.CountServerErrorsSince(since)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if got != 3 {
		t.Errorf("server errors since %s = %d, want 3", since.Format(time.RFC3339), got)
	}
}
