package store

import (
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// schemaOf returns the definition of every object in the database.
func schemaOf(t *testing.T, s *Store) (out []string) {
	t.Helper()
	rows, err := s.db.Query(`SELECT name || ': ' || COALESCE(sql, '') FROM sqlite_master ORDER BY name`)
	if err != nil {
		t.Fatalf("read schema: %v", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Errorf("close schema rows: %v", err)
		}
	}()
	for rows.Next() {
		var def string
		if err := rows.Scan(&def); err != nil {
			t.Fatalf("scan schema: %v", err)
		}
		out = append(out, def)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read schema: %v", err)
	}
	return out
}

// execAll runs statements that shape a database for a test.
func execAll(t *testing.T, s *Store, stmts ...string) {
	t.Helper()
	for _, stmt := range stmts {
		if _, err := s.db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
}

// TestFailedMigrationLeavesTheOldSchema checks an upgrade that fails after its
// first steps undoes them, so the program that made the database can still use
// it. The database lacks a whole table, which the upgrade adds first, and its
// accounts are a view, which can take no new column.
func TestFailedMigrationLeavesTheOldSchema(t *testing.T) {
	s := openTemp(t)
	execAll(t, s,
		`INSERT INTO accounts(label, auth_token, ct0) VALUES('alice', 'at', 'ct')`,
		`DROP TABLE account_locks`,
		`ALTER TABLE accounts RENAME TO people`,
		`CREATE VIEW accounts AS SELECT id, label FROM people`)
	before := schemaOf(t, s)

	if err := s.migrate(); err == nil {
		t.Fatal("the upgrade reported no error")
	}

	if after := schemaOf(t, s); !slices.Equal(after, before) {
		t.Errorf("schema after the failed upgrade:\n%q\nwant the old one:\n%q", after, before)
	}
	var label string
	if err := s.db.QueryRow(`SELECT label FROM accounts`).Scan(&label); err != nil || label != "alice" {
		t.Errorf("account after the failed upgrade = %q, %v; want alice", label, err)
	}
}

// TestUpgradeKeepsLogsWithoutARequestID checks a database made before request ids
// keeps its rows, and that a row with an id is found by it.
func TestUpgradeKeepsLogsWithoutARequestID(t *testing.T) {
	const id = "0123456789abcdef"
	s := openTemp(t)
	execAll(t, s,
		`ALTER TABLE request_logs DROP COLUMN request_id`,
		`INSERT INTO request_logs(method, path, status, duration_ms) VALUES('GET', '/v1/old', 200, 1)`)
	if err := s.migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := s.InsertLog(RequestLog{Method: "GET", Path: "/v1/new", Status: 200, RequestID: id}); err != nil {
		t.Fatalf("InsertLog: %v", err)
	}
	for filter, want := range map[string][]string{"": {"/v1/new " + id, "/v1/old "}, id: {"/v1/new " + id}, id[1:]: nil} {
		logs, err := s.ListLogs(LogFilter{Path: filter})
		if err != nil {
			t.Fatalf("ListLogs(%q): %v", filter, err)
		}
		var got []string
		for _, l := range logs {
			got = append(got, l.Path+" "+l.RequestID)
		}
		if !slices.Equal(got, want) {
			t.Errorf("filter %q lists %q, want %q", filter, got, want)
		}
		if n, err := s.CountLogsFiltered(LogFilter{Path: filter}); err != nil || n != len(want) {
			t.Errorf("filter %q counts %d, %v; want %d", filter, n, err, len(want))
		}
	}
}

// TestOpenDoesNotWaitForAWriter checks a database with the current schema opens
// while another program writes to it: the backup and reset-admin commands run
// beside the server.
func TestOpenDoesNotWaitForAWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	writer := openAt(t, path)
	tx, err := writer.db.Begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() {
		if err := tx.Rollback(); err != nil {
			t.Errorf("rollback: %v", err)
		}
	}()
	if _, err := tx.Exec(`INSERT INTO settings(key, value) VALUES('k', 'v')`); err != nil {
		t.Fatalf("write: %v", err)
	}
	start := time.Now()
	openAt(t, path)
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the open took %v, want no wait for the writer", took)
	}
}
