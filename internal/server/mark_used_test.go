package server

import (
	"path/filepath"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// closedStoreServer returns a server whose store refuses every write.
func closedStoreServer(t *testing.T) *Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "closed.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	return &Server{store: st}
}

// TestMarkUsedLogsStoreFailure checks a use record the store cannot save is
// logged with its id, because the account record feeds the daily cap and a
// silent miss would undercount it.
func TestMarkUsedLogsStoreFailure(t *testing.T) {
	s := closedStoreServer(t)
	buf := captureLog(t)
	s.markAccountUsed(t.Context(), 5)
	s.markAPIKeyUsed(t.Context(), 9)
	out := buf.String()
	for _, want := range []string{"mark account 5 used", "mark API key 9 used"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

// TestMarkAccountUsedCountsTheDay checks a saved use bumps the account's daily
// count, without a log line.
func TestMarkAccountUsedCountsTheDay(t *testing.T) {
	s := voteGuardServer(t, true)
	accts, err := s.store.ListAccounts()
	if err != nil || len(accts) != 1 {
		t.Fatalf("list accounts: %v (%d)", err, len(accts))
	}
	buf := captureLog(t)
	s.markAccountUsed(t.Context(), accts[0].ID)
	got, err := s.store.GetAccount(accts[0].ID)
	if err != nil {
		t.Fatalf("get account: %v", err)
	}
	if got.DailyCount != 1 {
		t.Errorf("daily count = %d, want 1", got.DailyCount)
	}
	if buf.Len() != 0 {
		t.Errorf("log = %q, want nothing", buf.String())
	}
}
