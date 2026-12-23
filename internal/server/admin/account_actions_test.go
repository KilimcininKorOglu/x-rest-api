package admin

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// accountNow reads one account from the store.
func accountNow(t *testing.T, st *store.Store, id int64) store.Account {
	t.Helper()
	a, err := st.GetAccount(id)
	if err != nil {
		t.Fatalf("GetAccount(%d): %v", id, err)
	}
	return a
}

// TestFailedAccountTestClaimsNoState checks a failed test of an account that is
// turned off does not tell the operator the account is enabled.
func TestFailedAccountTestClaimsNoState(t *testing.T) {
	st, id := signedInStore(t)
	if err := st.DisableAccount(id, "test"); err != nil {
		t.Fatalf("DisableAccount: %v", err)
	}
	h := New(st, nil, func(int64) (string, bool, error) { return "", false, errors.New("x.com timed out") }, nil)

	flash := flashOf(t, asA(h, "/accounts/"+idString(id)+"/test", url.Values{}))

	if !strings.HasPrefix(flash, "err|") || !strings.Contains(flash, "x.com timed out") || strings.Contains(flash, "enabled") {
		t.Errorf("flash %q; want the error and no claim that the account is enabled", flash)
	}
	if accountNow(t, st, id).Enabled {
		t.Error("the failed test turned the account on")
	}
}
