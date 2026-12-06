package store

import (
	"database/sql"
	"errors"
	"testing"
)

// TestFirstEnabledAccountSkipsDisabled checks that the account whose cookies load
// x.com/home is never a disabled one: an operator disables an account whose
// cookies x.com rejected, so it must not be sent again.
func TestFirstEnabledAccountSkipsDisabled(t *testing.T) {
	s := openTemp(t)
	if _, err := s.CreateAccount("off", "at-off", "ct-off", false); err != nil {
		t.Fatalf("create off: %v", err)
	}
	onID, err := s.CreateAccount("on", "at-on", "ct-on", true)
	if err != nil {
		t.Fatalf("create on: %v", err)
	}
	if _, err := s.CreateAccount("later", "at-later", "ct-later", true); err != nil {
		t.Fatalf("create later: %v", err)
	}
	a, err := s.FirstEnabledAccount()
	if err != nil {
		t.Fatalf("FirstEnabledAccount: %v", err)
	}
	if a.ID != onID || a.AuthToken != "at-on" || a.CT0 != "ct-on" {
		t.Errorf("got account %d (%q), want the first enabled one %d", a.ID, a.Label, onID)
	}
}

// TestFirstEnabledAccountNone checks the no-account case reports sql.ErrNoRows
// instead of returning an empty account whose blank cookies would be sent.
func TestFirstEnabledAccountNone(t *testing.T) {
	s := openTemp(t)
	if _, err := s.FirstEnabledAccount(); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("empty store: err = %v, want sql.ErrNoRows", err)
	}
	if _, err := s.CreateAccount("off", "at-off", "ct-off", false); err != nil {
		t.Fatalf("create off: %v", err)
	}
	if _, err := s.FirstEnabledAccount(); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("only disabled accounts: err = %v, want sql.ErrNoRows", err)
	}
}
