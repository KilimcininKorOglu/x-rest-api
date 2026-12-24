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
