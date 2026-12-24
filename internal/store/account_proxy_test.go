package store

import (
	"database/sql"
	"errors"
	"testing"
)

// TestMigrateUpgradesTheFirstAccounts checks a database whose accounts lack every
// later column gets them on the next start. Its accounts keep their cookies, send
// through the Settings proxy (an empty proxy) and have no request counted.
func TestMigrateUpgradesTheFirstAccounts(t *testing.T) {
	s := openTemp(t)
	execAll(t, s,
		`ALTER TABLE accounts DROP COLUMN error_msg`,
		`ALTER TABLE accounts DROP COLUMN daily_count`,
		`ALTER TABLE accounts DROP COLUMN daily_date`,
		`ALTER TABLE accounts DROP COLUMN proxy`,
		`INSERT INTO accounts(id, label, auth_token, ct0, enabled) VALUES(7, 'alice', 'at-old', 'ct-old', 1)`)

	if err := s.migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	a, err := s.GetAccount(7)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if a.Label != "alice" || a.AuthToken != "at-old" || a.CT0 != "ct-old" {
		t.Errorf("migrated account = %+v, want the stored label and cookies", a)
	}
	if a.Proxy != "" || a.ErrorMsg != "" || a.DailyCount != 0 {
		t.Errorf("migrated account = proxy %q, error %q, count %d; want empty ones", a.Proxy, a.ErrorMsg, a.DailyCount)
	}
}

// TestAccountProxyRoundTrip checks the proxy an account is added with, and a
// later change, are what the account reads back.
func TestAccountProxyRoundTrip(t *testing.T) {
	s := openTemp(t)
	id, err := s.CreateAccountVia("alice", "at", "ct", "http://proxy.example.com:8080", true)
	if err != nil {
		t.Fatalf("CreateAccountVia: %v", err)
	}
	if err := s.SetAccountProxy(id, "socks5://proxy.example.com:1080"); err != nil {
		t.Fatalf("SetAccountProxy: %v", err)
	}
	a, err := s.GetAccount(id)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if a.Proxy != "socks5://proxy.example.com:1080" {
		t.Errorf("proxy = %q, want the changed one", a.Proxy)
	}
}

// TestSetAccountProxyUnknownAccount checks a proxy change for an account that
// does not exist is an error, not a silent success.
func TestSetAccountProxyUnknownAccount(t *testing.T) {
	s := openTemp(t)
	if err := s.SetAccountProxy(999, "http://proxy.example.com:8080"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("SetAccountProxy(999) = %v, want sql.ErrNoRows", err)
	}
}
