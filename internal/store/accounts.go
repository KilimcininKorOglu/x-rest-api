package store

import (
	"database/sql"
	"errors"
	"time"

	sqlite3 "modernc.org/sqlite/lib"
)

const accountCols = `id, label, auth_token, ct0, enabled, status, error_msg, cooldown_until, last_used_at, daily_count, daily_date, proxy, created_at`

// scanAccount reads one account row.
func scanAccount(sc interface{ Scan(...any) error }) (Account, error) {
	var a Account
	var enabled int
	var cooldown, lastUsed sql.NullTime
	err := sc.Scan(&a.ID, &a.Label, &a.AuthToken, &a.CT0, &enabled, &a.Status,
		&a.ErrorMsg, &cooldown, &lastUsed, &a.DailyCount, &a.DailyDate, &a.Proxy, &a.CreatedAt)
	if err != nil {
		return Account{}, err
	}
	a.Enabled = enabled != 0
	if cooldown.Valid {
		a.CooldownUntil = &cooldown.Time
	}
	if lastUsed.Valid {
		a.LastUsedAt = &lastUsed.Time
	}
	return a, nil
}

// DailyStamp is the UTC date key (YYYY-MM-DD) used for the per-account daily
// request counter.
func DailyStamp(t time.Time) string { return t.UTC().Format("2006-01-02") }

// CreateAccount inserts a new account that sends through the Settings proxy
// and returns its id.
func (s *Store) CreateAccount(label, authToken, ct0 string, enabled bool) (int64, error) {
	return s.CreateAccountVia(label, authToken, ct0, "", enabled)
}

// CreateAccountVia inserts a new account with its own proxy and returns its id.
// The proxy is written in the same insert, so the account never exists, not
// even for a moment, without the proxy it was added with.
func (s *Store) CreateAccountVia(label, authToken, ct0, proxy string, enabled bool, audit ...AuditEntry) (id int64, err error) {
	err = s.audited(audit, func(tx *sql.Tx) error {
		res, err := tx.Exec(
			`INSERT INTO accounts(label, auth_token, ct0, proxy, enabled) VALUES(?, ?, ?, ?, ?)`,
			label, authToken, ct0, proxy, boolInt(enabled))
		if err != nil {
			return labelError(err)
		}
		id, err = res.LastInsertId()
		return err
	})
	return id, err
}

// ErrLabelTaken reports that another account already has the label.
var ErrLabelTaken = errors.New("another account has this label")

// labelError turns a broken label constraint, the only unique column of an
// account besides its id, into ErrLabelTaken.
func labelError(err error) error {
	if violates(err, sqlite3.SQLITE_CONSTRAINT_UNIQUE) {
		return ErrLabelTaken
	}
	return err
}

// SetAccountProxy changes the proxy one account sends through; empty means
// the Settings proxy.
func (s *Store) SetAccountProxy(id int64, proxy string, audit ...AuditEntry) error {
	return s.audited(audit, func(tx *sql.Tx) error {
		return matched(tx.Exec(`UPDATE accounts SET proxy = ? WHERE id = ?`, proxy, id))
	})
}

// ListAccounts returns all accounts ordered by id.
func (s *Store) ListAccounts() (_ []Account, err error) {
	rows, err := s.db.Query(`SELECT ` + accountCols + ` FROM accounts ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer closeJoin(rows, &err)
	return collectAccounts(rows)
}

// OverDailyCap reports whether a has used up the per-day request cap on the
// UTC day of now. A limit of 0 or less means no cap. Rotation and the panel
// both use this, so they agree on which accounts are benched.
func OverDailyCap(a Account, limit int, now time.Time) bool {
	return limit > 0 && a.DailyDate == DailyStamp(now) && a.DailyCount >= limit
}

// FirstEnabledAccount returns the enabled account with the lowest id, or
// sql.ErrNoRows when every account is disabled or none exists.
func (s *Store) FirstEnabledAccount() (Account, error) {
	row := s.db.QueryRow(`SELECT ` + accountCols + ` FROM accounts WHERE enabled = 1 ORDER BY id LIMIT 1`)
	return scanAccount(row)
}

func collectAccounts(rows *sql.Rows) ([]Account, error) {
	var out []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// GetAccount returns one account by id.
func (s *Store) GetAccount(id int64) (Account, error) {
	row := s.db.QueryRow(`SELECT `+accountCols+` FROM accounts WHERE id = ?`, id)
	return scanAccount(row)
}

// GetAccountByLabel returns one account by label.
func (s *Store) GetAccountByLabel(label string) (Account, error) {
	row := s.db.QueryRow(`SELECT `+accountCols+` FROM accounts WHERE label = ?`, label)
	return scanAccount(row)
}

// UpdateAccount updates the editable fields of an account. It returns
// sql.ErrNoRows when no account has the id.
func (s *Store) UpdateAccount(id int64, label, authToken, ct0 string, enabled bool, audit ...AuditEntry) error {
	return s.audited(audit, func(tx *sql.Tx) error {
		return matched(tx.Exec(
			`UPDATE accounts SET label = ?, auth_token = ?, ct0 = ?, enabled = ? WHERE id = ?`,
			label, authToken, ct0, boolInt(enabled), id))
	})
}

// SetAccountLabel renames one account. The label is the account's x.com handle,
// refreshed from the cookies whenever they are verified. It returns
// ErrLabelTaken when another account has the label, sql.ErrNoRows when no
// account has the id.
func (s *Store) SetAccountLabel(id int64, label string, audit ...AuditEntry) error {
	return s.audited(audit, func(tx *sql.Tx) error {
		return labelError(matched(tx.Exec(`UPDATE accounts SET label = ? WHERE id = ?`, label, id)))
	})
}

// DeleteAccount removes an account and its per-op locks, and disables the API
// keys bound to it. The foreign key clears their binding, and an enabled key
// without one may act as any account. All of it happens or none, so a failed
// delete leaves no such key. The locks also cascade via the foreign key, but
// the explicit delete keeps cleanup independent of the foreign_keys pragma. It
// returns sql.ErrNoRows when no account has the id.
func (s *Store) DeleteAccount(id int64, audit ...AuditEntry) error {
	return s.audited(audit, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE api_keys SET enabled = 0 WHERE bound_account_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM account_locks WHERE account_id = ?`, id); err != nil {
			return err
		}
		return matched(tx.Exec(`DELETE FROM accounts WHERE id = ?`, id))
	})
}

// UseAccount records a use of the account and counts it for the UTC day, unless
// the day's count already is at limit: then it changes nothing and returns
// false. A limit of 0 or less means no cap. The check and the count are one
// statement, so requests that run at the same time cannot pass the cap together.
func (s *Store) UseAccount(id int64, limit int) (bool, error) {
	now := time.Now().UTC()
	today := DailyStamp(now)
	res, err := s.db.Exec(
		`UPDATE accounts SET last_used_at = ?, status = 'ok',
		   daily_count = CASE WHEN daily_date = ? THEN daily_count + 1 ELSE 1 END,
		   daily_date = ?
		 WHERE id = ? AND (? <= 0 OR daily_date <> ? OR daily_count < ?)`,
		now, today, today, id, limit, today, limit)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DisableAccount turns an account off with a reason, for a ban or auth failure.
// The operator re-enables it from the admin panel after fixing the cookies.
func (s *Store) DisableAccount(id int64, reason string) error {
	_, err := s.db.Exec(
		`UPDATE accounts SET enabled = 0, status = 'error', error_msg = ? WHERE id = ?`,
		reason, id)
	return err
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
