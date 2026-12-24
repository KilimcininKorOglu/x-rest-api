package server

import (
	"path/filepath"
	"strings"
	"testing"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// TestDisableBannedLogsStoreFailure checks a ban that the store cannot save is
// logged with the account id, so a banned account never stays enabled without
// a trace.
func TestDisableBannedLogsStoreFailure(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "ban.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	buf := captureLog(t)
	s := &Server{store: st}
	s.disableBanned(t.Context(), 7, &xapi.UpstreamError{Status: 401, Code: 32, Msg: "Could not authenticate you"})
	if out := buf.String(); !strings.Contains(out, "disable banned account 7") {
		t.Errorf("log = %q, want the failed disable of account 7", out)
	}
}

// TestDisableBannedDisablesAccount checks a ban disables the account and records
// the x.com reason, without a log line.
func TestDisableBannedDisablesAccount(t *testing.T) {
	s := voteGuardServer(t, true)
	accts, err := s.store.ListAccounts()
	if err != nil || len(accts) != 1 {
		t.Fatalf("list accounts: %v (%d)", err, len(accts))
	}
	buf := captureLog(t)
	s.disableBanned(t.Context(), accts[0].ID, &xapi.UpstreamError{Status: 401, Code: 32, Msg: "Could not authenticate you"})
	got, err := s.store.GetAccount(accts[0].ID)
	if err != nil {
		t.Fatalf("get account: %v", err)
	}
	if got.Enabled || !strings.Contains(got.ErrorMsg, "x.com code 32") {
		t.Errorf("account = enabled %v, error %q; want disabled with code 32", got.Enabled, got.ErrorMsg)
	}
	if buf.Len() != 0 {
		t.Errorf("log = %q, want nothing", buf.String())
	}
}
