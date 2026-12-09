//go:build live

package xapi

import "testing"

// TestLiveSuspended checks verify_credentials, sent with a transaction id, still
// carries the suspended flag for the live account, which is not suspended.
func TestLiveSuspended(t *testing.T) {
	acct := loadLiveAccount(t)
	c := NewClientFor(newLiveSession(t, acct), acct)
	suspended, err := c.Suspended()
	if err != nil {
		t.Fatalf("Suspended: %v", err)
	}
	if suspended {
		t.Errorf("Suspended = true for the live account, want false")
	}
}
