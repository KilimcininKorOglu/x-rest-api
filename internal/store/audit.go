package store

import (
	"database/sql"
	"time"
)

// AuditEntry is one action of the operator in the panel. The admin is kept by
// name, so the trail outlives a reset admin. The caller leaves every password,
// cookie, API key and proxy credential out of it.
type AuditEntry struct {
	ID       int64
	TS       time.Time
	Admin    string
	RemoteIP string
	Action   string
	Target   string
	OldValue string
	NewValue string
}

// ActionSignInFailed is the action of a refused sign-in. It is the one entry a
// caller without a session can cause.
const ActionSignInFailed = "sign-in failed"

// auditKeep is how many audit rows stay; the oldest ones go first. Failed
// sign-ins have a smaller limit of their own, so an attacker who guesses
// passwords cannot push the other rows out.
const (
	auditKeep        = 10000
	failedSignInKeep = 1000
)

// audited runs fn and writes the audit entries in one transaction, so a change
// that cannot be recorded does not happen.
func (s *Store) audited(audit []AuditEntry, fn func(*sql.Tx) error) error {
	return s.inTx(func(tx *sql.Tx) error {
		if err := fn(tx); err != nil {
			return err
		}
		return addAudit(tx, audit)
	})
}

func addAudit(tx *sql.Tx, audit []AuditEntry) error {
	if len(audit) == 0 {
		return nil
	}
	for _, e := range audit {
		_, err := tx.Exec(
			`INSERT INTO audit_log(admin, remote_ip, action, target, old_value, new_value) VALUES(?, ?, ?, ?, ?, ?)`,
			e.Admin, e.RemoteIP, e.Action, e.Target, e.OldValue, e.NewValue)
		if err != nil {
			return err
		}
	}
	_, err := tx.Exec(
		`DELETE FROM audit_log WHERE action = ?1 AND id <=
		 (SELECT id FROM audit_log WHERE action = ?1 ORDER BY id DESC LIMIT 1 OFFSET ?2)`,
		ActionSignInFailed, failedSignInKeep)
	if err != nil {
		return err
	}
	_, err = tx.Exec(
		`DELETE FROM audit_log WHERE id <= (SELECT id FROM audit_log ORDER BY id DESC LIMIT 1 OFFSET ?)`, auditKeep)
	return err
}

// RecordAudit writes entries for an action that already ran.
func (s *Store) RecordAudit(audit ...AuditEntry) error {
	return s.audited(audit, func(*sql.Tx) error { return nil })
}

// CountAudit returns the number of audit rows.
func (s *Store) CountAudit() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM audit_log`).Scan(&n)
	return n, err
}

// ListAudit returns audit rows, newest first.
func (s *Store) ListAudit(limit, offset int) (_ []AuditEntry, err error) {
	rows, err := s.db.Query(
		`SELECT id, ts, admin, remote_ip, action, target, old_value, new_value
		 FROM audit_log ORDER BY id DESC LIMIT ? OFFSET ?`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer closeJoin(rows, &err)
	var out []AuditEntry
	for rows.Next() {
		var e AuditEntry
		if err := rows.Scan(&e.ID, &e.TS, &e.Admin, &e.RemoteIP, &e.Action, &e.Target, &e.OldValue, &e.NewValue); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
