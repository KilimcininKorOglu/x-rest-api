package store

import (
	"database/sql"
	"errors"
	"testing"
)

// TestMigrateAddsAccountProxy checks a database made before accounts had a
// proxy gets the column on the next start, and its accounts keep their
// cookies and send through the Settings proxy (an empty proxy).
func TestMigrateAddsAccountProxy(t *testing.T) {
	s := openTemp(t)
	if _, err := s.db.Exec(`ALTER TABLE accounts DROP COLUMN proxy`); err != nil {
		t.Fatalf("drop proxy column: %v", err)
	}
	res, err := s.db.Exec(`INSERT INTO accounts(label, auth_token, ct0, enabled) VALUES('alice', 'at-old', 'ct-old', 1)`)
	if err != nil {
		t.Fatalf("insert old account: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatalf("LastInsertId: %v", err)
	}

	if err := s.migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	a, err := s.GetAccount(id)
	if err != nil {
		t.Fatalf("GetAccount: %v", err)
	}
	if a.Proxy != "" || a.AuthToken != "at-old" || a.CT0 != "ct-old" {
		t.Errorf("migrated account = proxy %q, cookies kept %v; want empty proxy and kept cookies",
			a.Proxy, a.AuthToken == "at-old" && a.CT0 == "ct-old")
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
