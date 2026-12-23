package store

import (
	"errors"
	"testing"
	"time"
)

// TestStaleAdminCannotSignInOrChangePassword checks what happens to requests
// that verified the old password just before it changed: a sign-in gets no
// session, and a second change does not overwrite the first.
func TestStaleAdminCannotSignInOrChangePassword(t *testing.T) {
	s := openTemp(t)
	id, err := s.CreateAdmin("example_admin", "old hash")
	if err != nil {
		t.Fatalf("CreateAdmin: %v", err)
	}
	stale, err := s.GetAdmin(id)
	if err != nil {
		t.Fatalf("GetAdmin: %v", err)
	}
	if err := s.SetAdminPassword(stale, "new hash"); err != nil {
		t.Fatalf("SetAdminPassword: %v", err)
	}

	if err := s.CreateSession("late", stale, time.Now().Add(time.Hour)); !errors.Is(err, ErrAdminChanged) {
		t.Errorf("late sign-in: err = %v, want ErrAdminChanged", err)
	}
	if _, ok := s.SessionAdminID("late"); ok {
		t.Error("the late sign-in has a session")
	}
	if err := s.SetAdminPassword(stale, "other hash"); !errors.Is(err, ErrAdminChanged) {
		t.Errorf("late change: err = %v, want ErrAdminChanged", err)
	}
	u, err := s.GetAdmin(id)
	if err != nil || u.PasswordHash != "new hash" {
		t.Errorf("stored hash %q, %v; want the first change", u.PasswordHash, err)
	}
}
