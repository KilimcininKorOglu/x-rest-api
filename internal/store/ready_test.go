package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"testing/synctest"
)

// TestReadyNeedsTheTables checks a database whose tables are gone is not ready,
// though it still answers a query that reads none.
func TestReadyNeedsTheTables(t *testing.T) {
	s := openTemp(t)
	if err := s.Ready(t.Context()); err != nil {
		t.Fatalf("a new database: %v", err)
	}
	if _, err := s.db.Exec(`DROP TABLE settings`); err != nil {
		t.Fatalf("drop table: %v", err)
	}
	if err := s.Ready(t.Context()); err == nil {
		t.Error("a database without its tables is ready")
	}
}

// TestReadyDoesNotHang checks the check ends by itself while another statement
// holds the only connection.
func TestReadyDoesNotHang(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := openTemp(t)
		err := s.inTx(func(*sql.Tx) error {
			// The outer limit only ends a check that has none of its own.
			ctx, cancel := context.WithTimeoutCause(t.Context(), 10*readyTimeout, errors.New("hung"))
			defer cancel()
			if err := s.Ready(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("err = %v, want the deadline", err)
			}
			if ctx.Err() != nil {
				t.Error("the check did not end by itself")
			}
			return nil
		})
		if err != nil {
			t.Fatalf("transaction: %v", err)
		}
	})
}
