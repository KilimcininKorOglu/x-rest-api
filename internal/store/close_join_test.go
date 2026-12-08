package store

import (
	"errors"
	"testing"
)

type closer struct{ err error }

func (c closer) Close() error { return c.err }

// TestCloseJoinKeepsCloseError checks a failed close is joined into the result
// error, both alone and beside an earlier error, so neither is dropped.
func TestCloseJoinKeepsCloseError(t *testing.T) {
	closeErr := errors.New("rows close failed")
	var err error
	closeJoin(closer{closeErr}, &err)
	if !errors.Is(err, closeErr) {
		t.Errorf("err = %v, want the close error", err)
	}

	scanErr := errors.New("scan failed")
	err = scanErr
	closeJoin(closer{closeErr}, &err)
	if !errors.Is(err, scanErr) || !errors.Is(err, closeErr) {
		t.Errorf("err = %v, want both the scan and the close error", err)
	}
}

// TestCloseJoinLeavesSuccessAlone checks a clean close keeps a nil result nil.
func TestCloseJoinLeavesSuccessAlone(t *testing.T) {
	var err error
	closeJoin(closer{}, &err)
	if err != nil {
		t.Errorf("err = %v, want nil", err)
	}
}
