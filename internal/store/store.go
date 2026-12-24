package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"modernc.org/sqlite"

	"x-rest-api/internal/logging"
)

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the SQLite database at path, applies pragmas,
// runs migrations, and tightens the file permissions because it holds plaintext
// cookies and API keys.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("store: mkdir %s: %w", dir, err)
		}
	}
	dsn := path + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(on)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open: %w", err)
	}
	db.SetMaxOpenConns(1) // SQLite writer is single; keep it simple and safe.

	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		return nil, errors.Join(err, db.Close())
	}
	if err := os.Chmod(path, 0o600); err != nil {
		// Non-fatal: the DB works, but warn since it holds secrets.
		logging.Warnf(context.Background(), "store: chmod %s: %v", path, err)
	}
	return s, nil
}

// ErrStorage marks a database failure inside an operation that also reports
// x.com's errors, so its caller can tell the two apart.
var ErrStorage = errors.New("database failure")

// violates reports whether err is the SQLite constraint failure code.
func violates(err error, code int) bool {
	var serr *sqlite.Error
	return errors.As(err, &serr) && serr.Code() == code
}

// Close closes the underlying database.
func (s *Store) Close() error { return s.db.Close() }

// readyTimeout bounds Ready. The store has one connection, so a statement that
// hangs would otherwise make the check hang too.
const readyTimeout = 2 * time.Second

// Ready returns an error when the database does not answer a read of a stored
// table in time. A read of no table would succeed on a broken database.
func (s *Store) Ready(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	var any bool
	return s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM settings)`).Scan(&any)
}

// inTx runs fn in one transaction, so all its statements take effect or none.
func (s *Store) inTx(fn func(*sql.Tx) error) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		return errors.Join(err, tx.Rollback())
	}
	return tx.Commit()
}

// closeJoin closes c and joins a close error into *err. Deferred on a named
// error result, it keeps a failed rows.Close from being dropped.
func closeJoin(c io.Closer, err *error) {
	*err = errors.Join(*err, c.Close())
}
