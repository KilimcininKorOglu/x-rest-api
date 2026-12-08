package main

import (
	"errors"
	"testing"
)

type failingCloser struct{ err error }

func (f failingCloser) Close() error { return f.err }

// TestJoinCloseKeepsShutdownError checks a failed database close reaches run's
// result, alone and beside the error that ended the server.
func TestJoinCloseKeepsShutdownError(t *testing.T) {
	closeErr := errors.New("database close failed")
	var err error
	joinClose(failingCloser{closeErr}, &err)
	if !errors.Is(err, closeErr) {
		t.Errorf("err = %v, want the close error", err)
	}

	serveErr := errors.New("listen failed")
	err = serveErr
	joinClose(failingCloser{closeErr}, &err)
	if !errors.Is(err, serveErr) || !errors.Is(err, closeErr) {
		t.Errorf("err = %v, want both the serve and the close error", err)
	}
}
