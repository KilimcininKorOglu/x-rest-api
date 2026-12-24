package store

import (
	"database/sql"
	"fmt"
)

// schema is applied idempotently on every Open.
const schema = `
CREATE TABLE IF NOT EXISTS settings (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS admin_users (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  username      TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS admin_sessions (
  id            TEXT PRIMARY KEY,
  admin_user_id INTEGER NOT NULL REFERENCES admin_users(id) ON DELETE CASCADE,
  created_at    DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  expires_at    DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS accounts (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  label          TEXT NOT NULL UNIQUE,
  auth_token     TEXT NOT NULL,
  ct0            TEXT NOT NULL,
  enabled        INTEGER NOT NULL DEFAULT 1,
  status         TEXT NOT NULL DEFAULT 'ok',
  error_msg      TEXT NOT NULL DEFAULT '',
  cooldown_until DATETIME,
  last_used_at   DATETIME,
  daily_count    INTEGER NOT NULL DEFAULT 0,
  daily_date     TEXT NOT NULL DEFAULT '',
  proxy          TEXT NOT NULL DEFAULT '',
  created_at     DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS api_keys (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  name             TEXT NOT NULL,
  key              TEXT NOT NULL UNIQUE,
  enabled          INTEGER NOT NULL DEFAULT 1,
  can_write        INTEGER NOT NULL DEFAULT 0,
  bound_account_id INTEGER REFERENCES accounts(id) ON DELETE SET NULL,
  last_used_at     DATETIME,
  created_at       DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS request_logs (
  id              INTEGER PRIMARY KEY AUTOINCREMENT,
  ts              DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  api_key_id      INTEGER,
  account_id      INTEGER,
  method          TEXT NOT NULL,
  path            TEXT NOT NULL,
  query           TEXT NOT NULL DEFAULT '',
  status          INTEGER NOT NULL,
  duration_ms     INTEGER NOT NULL,
  upstream_status INTEGER,
  error           TEXT NOT NULL DEFAULT '',
  remote_ip       TEXT NOT NULL DEFAULT '',
  request_id      TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_request_logs_ts ON request_logs(ts DESC);

CREATE TABLE IF NOT EXISTS audit_log (
  id        INTEGER PRIMARY KEY AUTOINCREMENT,
  ts        DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
  admin     TEXT NOT NULL,
  remote_ip TEXT NOT NULL,
  action    TEXT NOT NULL,
  target    TEXT NOT NULL,
  old_value TEXT NOT NULL,
  new_value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS query_ids (
  operation  TEXT PRIMARY KEY,
  query_id   TEXT NOT NULL,
  updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS feature_flags (
  operation TEXT PRIMARY KEY,
  flags     TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS account_locks (
  account_id   INTEGER NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
  op           TEXT NOT NULL,
  unlock_until DATETIME NOT NULL,
  PRIMARY KEY (account_id, op)
);

CREATE TABLE IF NOT EXISTS feeds (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  api_key_id INTEGER NOT NULL REFERENCES api_keys(id) ON DELETE CASCADE,
  token_hash TEXT NOT NULL UNIQUE,
  kind       TEXT NOT NULL,
  target     TEXT NOT NULL,
  count      INTEGER NOT NULL,
  created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);
`

// addedColumn is a column a table got after its first release. The table's
// CREATE TABLE in schema has it too, for a new database.
type addedColumn struct{ table, name, ddl string }

var addedColumns = []addedColumn{
	{"accounts", "error_msg", `ALTER TABLE accounts ADD COLUMN error_msg TEXT NOT NULL DEFAULT ''`},
	{"accounts", "daily_count", `ALTER TABLE accounts ADD COLUMN daily_count INTEGER NOT NULL DEFAULT 0`},
	{"accounts", "daily_date", `ALTER TABLE accounts ADD COLUMN daily_date TEXT NOT NULL DEFAULT ''`},
	{"accounts", "proxy", `ALTER TABLE accounts ADD COLUMN proxy TEXT NOT NULL DEFAULT ''`},
	{"request_logs", "request_id", `ALTER TABLE request_logs ADD COLUMN request_id TEXT NOT NULL DEFAULT ''`},
}

// migrate brings the database to the current schema in one transaction, so an
// upgrade that fails leaves the old schema in place. On a current database it
// writes nothing, because the commands open the file while the server runs.
func (s *Store) migrate() error {
	err := s.inTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(schema); err != nil {
			return err
		}
		for _, c := range addedColumns {
			if err := c.addTo(tx); err != nil {
				return fmt.Errorf("add %s.%s: %w", c.table, c.name, err)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: migrate: %w", err)
	}
	return nil
}

// addTo adds the column unless its table has it. SQLite has no ADD COLUMN IF NOT
// EXISTS.
func (c addedColumn) addTo(tx *sql.Tx) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, c.table, c.name).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err := tx.Exec(c.ddl)
	return err
}
