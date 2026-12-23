package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"time"
)

// CountAdmins returns how many admin users exist (0 means first-run setup).
func (s *Store) CountAdmins() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM admin_users`).Scan(&n)
	return n, err
}

// ErrAdminExists reports that the first admin was already created.
var ErrAdminExists = errors.New("admin already exists")

// CreateAdmin inserts the first admin user with an already-hashed password. It
// checks for an existing admin in the same statement and returns ErrAdminExists
// when there is one, so of two setups at the same time only one succeeds.
func (s *Store) CreateAdmin(username, passwordHash string) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO admin_users(username, password_hash)
		 SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM admin_users)`,
		username, passwordHash)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, ErrAdminExists
	}
	return res.LastInsertId()
}

// GetAdminByUsername returns an admin user by username.
func (s *Store) GetAdminByUsername(username string) (AdminUser, error) {
	var u AdminUser
	err := s.db.QueryRow(
		`SELECT id, username, password_hash, created_at FROM admin_users WHERE username = ?`,
		username).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt)
	return u, err
}

// GetAdmin returns an admin user by id.
func (s *Store) GetAdmin(id int64) (AdminUser, error) {
	var u AdminUser
	err := s.db.QueryRow(
		`SELECT id, username, password_hash, created_at FROM admin_users WHERE id = ?`,
		id).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.CreatedAt)
	return u, err
}

// ErrAdminChanged reports that an admin's password changed, or the admin was
// removed, after the caller read it.
var ErrAdminChanged = errors.New("the admin password was changed meanwhile")

// sameAdmin turns the result of a statement that matches the admin's id and
// password hash into ErrAdminChanged when it matched no row.
func sameAdmin(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrAdminChanged
	}
	return err
}

// SetAdminPassword replaces the password hash of u and ends every session of
// that admin, both or neither. It returns ErrAdminChanged when the stored hash
// is no longer the one in u.
func (s *Store) SetAdminPassword(u AdminUser, newHash string) (err error) {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, tx.Rollback())
		}
	}()
	if err := sameAdmin(tx.Exec(
		`UPDATE admin_users SET password_hash = ? WHERE id = ? AND password_hash = ?`,
		newHash, u.ID, u.PasswordHash)); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM admin_sessions WHERE admin_user_id = ?`, u.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// EndSessions ends every session of an admin.
func (s *Store) EndSessions(adminUserID int64) error {
	_, err := s.db.Exec(`DELETE FROM admin_sessions WHERE admin_user_id = ?`, adminUserID)
	return err
}

// ResetAdmin deletes the admin from the database at dbPath; the sessions go
// with it through the foreign key. It works while a server has the database
// open. A missing database is an error, because opening it would create one.
func ResetAdmin(dbPath string) (err error) {
	if _, err := os.Stat(dbPath); err != nil {
		return fmt.Errorf("reset admin: %w", err)
	}
	s, err := Open(dbPath)
	if err != nil {
		return err
	}
	defer closeJoin(s, &err)
	res, err := s.db.Exec(`DELETE FROM admin_users`)
	if err != nil {
		return fmt.Errorf("reset admin: %w", err)
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return fmt.Errorf("reset admin: %s has no admin", dbPath)
	}
	return err
}

// CreateSession stores a server-side session for u. It returns ErrAdminChanged
// when the stored password hash is no longer the one in u, so a sign-in that
// checked the old password just before a change gets no session.
func (s *Store) CreateSession(id string, u AdminUser, expiresAt time.Time) error {
	return sameAdmin(s.db.Exec(
		`INSERT INTO admin_sessions(id, admin_user_id, expires_at)
		 SELECT ?, id, ? FROM admin_users WHERE id = ? AND password_hash = ?`,
		id, expiresAt.UTC(), u.ID, u.PasswordHash))
}

// SessionAdminID returns the admin user id for a valid, unexpired session.
func (s *Store) SessionAdminID(sessionID string) (int64, bool) {
	var adminID int64
	var expires time.Time
	err := s.db.QueryRow(
		`SELECT admin_user_id, expires_at FROM admin_sessions WHERE id = ?`,
		sessionID).Scan(&adminID, &expires)
	if errors.Is(err, sql.ErrNoRows) || err != nil {
		return 0, false
	}
	if time.Now().UTC().After(expires) {
		return 0, false
	}
	return adminID, true
}

// DeleteSession removes a session (logout).
func (s *Store) DeleteSession(id string) error {
	_, err := s.db.Exec(`DELETE FROM admin_sessions WHERE id = ?`, id)
	return err
}
