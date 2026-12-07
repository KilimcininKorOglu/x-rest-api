package store

import (
	"testing"
	"time"
)

// insertLogAt writes a log row with an explicit timestamp. InsertLog lets the
// database stamp the row, so rows in the past need a direct insert.
func insertLogAt(t *testing.T, s *Store, ts time.Time, status int) {
	t.Helper()
	insertLogUp(t, s, ts, status, nil)
}

// insertLogUp is insertLogAt with the status x.com answered, nil when the
// request never got an x.com error.
func insertLogUp(t *testing.T, s *Store, ts time.Time, status int, upstream *int) {
	t.Helper()
	if _, err := s.db.Exec(
		`INSERT INTO request_logs(ts, method, path, status, duration_ms, upstream_status) VALUES(?, 'GET', '/v1/x', ?, 1, ?)`,
		sqliteStamp(ts), status, upstream); err != nil {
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

// TestCountFailedSince checks the dashboard's failure count takes, inside the
// window, every 5xx answer and every request x.com answered with an error,
// even one passed on as a 4xx (a 429 rate limit, a 403). A 4xx the server
// gave without asking x.com is the caller's own mistake and is not counted,
// nor is a success or a row before the window.
func TestCountFailedSince(t *testing.T) {
	s := openTemp(t)
	now := time.Now().UTC()
	since := now.Add(-24 * time.Hour)
	rateLimit, forbidden := 429, 403
	insertLogAt(t, s, now, 503)                                // counts
	insertLogAt(t, s, now.Add(-23*time.Hour), 500)             // counts
	insertLogAt(t, s, since, 502)                              // counts: the window is inclusive
	insertLogUp(t, s, now, 429, &rateLimit)                    // counts: x.com rate limit
	insertLogUp(t, s, now, 403, &forbidden)                    // counts: x.com refused the account
	insertLogAt(t, s, now.Add(-25*time.Hour), 502)             // before the window
	insertLogUp(t, s, now.Add(-25*time.Hour), 429, &rateLimit) // before the window
	insertLogAt(t, s, now, 404)                                // caller mistake, x.com not asked
	insertLogAt(t, s, now, 401)                                // bad API key
	insertLogAt(t, s, now.Add(-time.Minute), 200)              // success
	insertLogAt(t, s, now.Add(-48*time.Hour), 500)             // long before the window

	got, err := s.CountFailedSince(since)
	if err != nil {
		t.Fatalf("count: %v", err)
	}
	if got != 5 {
		t.Errorf("failed requests since %s = %d, want 5", since.Format(time.RFC3339), got)
	}
}
