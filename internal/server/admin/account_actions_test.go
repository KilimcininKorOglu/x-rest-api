package admin

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"slices"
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

// TestAccountToggleChangesOnlyTheSwitch checks Disable and Enable flip the
// account and keep its label, cookies and proxy.
func TestAccountToggleChangesOnlyTheSwitch(t *testing.T) {
	st, id := signedInStore(t)
	if err := st.SetAccountProxy(id, "http://proxy.example.com:8080"); err != nil {
		t.Fatalf("SetAccountProxy: %v", err)
	}
	h := New(st, nil, nil, nil)
	want := accountNow(t, st, id)
	for _, enabled := range []bool{false, true} {
		want.Enabled = enabled
		flash := flashOf(t, asA(h, "/accounts/"+idString(id)+"/toggle", url.Values{}))
		if got := accountNow(t, st, id); !strings.HasPrefix(flash, "ok|") || !reflect.DeepEqual(got, want) {
			t.Errorf("flash %q, account %+v; want an ok flash and %+v", flash, got, want)
		}
	}
}

// TestAccountToggleRejectsUnknownAccount checks a toggle of an id no account
// has reports an error and changes no account.
func TestAccountToggleRejectsUnknownAccount(t *testing.T) {
	st, id := signedInStore(t)
	flash := flashOf(t, asA(New(st, nil, nil, nil), "/accounts/"+idString(id+100)+"/toggle", url.Values{}))
	if !strings.HasPrefix(flash, "err|") {
		t.Errorf("flash %q, want an err flash", flash)
	}
	if !onlyAccount(t, st).Enabled {
		t.Error("the refused toggle turned the other account off")
	}
}

// TestAccountTestReportsTheProbe checks the panel tests the account the form
// names, and that a pass renames the account to the handle the cookies belong
// to while a failure leaves its label alone. A label is unique, so a handle
// another account holds changes neither.
func TestAccountTestReportsTheProbe(t *testing.T) {
	cases := []struct {
		name, handle string
		disabled     bool
		err          error
		flash, says  string
		label        string
	}{
		{"valid cookies", "renamed_user", false, nil, "ok|", "@renamed_user", "renamed_user"},
		{"transient failure", "", false, errors.New("x.com timed out"), "err|", "x.com timed out", "example_user"},
		{"refused cookies", "", true, errors.New("code 32"), "err|", "account disabled", "example_user"},
		{"handle of another account", "other_user", false, nil, "ok|", "label unchanged", "example_user"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st, id := signedInStore(t)
			other, err := st.CreateAccount("other_user", "at-0002", "ct0-0002", true)
			if err != nil {
				t.Fatalf("CreateAccount: %v", err)
			}
			var asked []int64
			h := New(st, nil, func(id int64) (string, bool, error) {
				asked = append(asked, id)
				return c.handle, c.disabled, c.err
			}, nil)

			flash := flashOf(t, asA(h, "/accounts/"+idString(id)+"/test", url.Values{}))

			if !slices.Equal(asked, []int64{id}) {
				t.Errorf("tested accounts %v, want only %d", asked, id)
			}
			if !strings.HasPrefix(flash, c.flash) || !strings.Contains(flash, c.says) {
				t.Errorf("flash %q, want type %q naming %q", flash, c.flash, c.says)
			}
			if got := accountNow(t, st, id).Label; got != c.label {
				t.Errorf("label %q, want %q", got, c.label)
			}
			if got := accountNow(t, st, other).Label; got != "other_user" {
				t.Errorf("the other account's label is %q, want it unchanged", got)
			}
		})
	}
}

// keyNow reads one API key by its plaintext value.
func keyNow(t *testing.T, st *store.Store, key string) store.APIKey {
	t.Helper()
	k, err := st.GetAPIKeyByKey(key)
	if err != nil {
		t.Fatalf("GetAPIKeyByKey(%s): %v", key, err)
	}
	return k
}

// TestKeyToggleChangesOnlyTheSwitch checks Disable and Enable flip the key and
// keep its name, write permission and bound account: a key that lost its
// binding could act as any account.
func TestKeyToggleChangesOnlyTheSwitch(t *testing.T) {
	st, accID := signedInStore(t)
	id, err := st.CreateAPIKey("writer", "k-0001", true, &accID)
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	h := New(st, nil, nil, nil)
	want := keyNow(t, st, "k-0001")
	for _, enabled := range []bool{false, true} {
		want.Enabled = enabled
		flash := flashOf(t, asA(h, "/keys/"+idString(id)+"/toggle", url.Values{}))
		if got := keyNow(t, st, "k-0001"); !strings.HasPrefix(flash, "ok|") || !reflect.DeepEqual(got, want) {
			t.Errorf("flash %q, key %+v; want an ok flash and %+v", flash, got, want)
		}
	}
}

// TestKeyDeleteRevokesTheKeyAndItsFeed checks a deleted key no longer exists,
// its feed address stops with it, and another key stays.
func TestKeyDeleteRevokesTheKeyAndItsFeed(t *testing.T) {
	st, _ := signedInStore(t)
	var ids [2]int64
	for i, key := range []string{"k-0001", "k-0002"} {
		var err error
		if ids[i], err = st.CreateAPIKey("reader", key, false, nil); err != nil {
			t.Fatalf("CreateAPIKey: %v", err)
		}
		if _, err := st.CreateFeed(ids[i], "feed-of-"+key, "user", "example_user", 20); err != nil {
			t.Fatalf("CreateFeed: %v", err)
		}
	}

	flash := flashOf(t, asA(New(st, nil, nil, nil), "/keys/"+idString(ids[0])+"/delete", url.Values{}))

	if !strings.HasPrefix(flash, "ok|") {
		t.Errorf("flash %q, want an ok flash", flash)
	}
	if k, err := st.GetAPIKeyByKey("k-0001"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("deleted key: %+v, err %v; want no row", k, err)
	}
	if f, err := st.FeedByTokenHash("feed-of-k-0001"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("feed of the deleted key: %+v, err %v; want no row", f, err)
	}
	if !keyNow(t, st, "k-0002").Enabled {
		t.Error("the other key was turned off")
	}
	if _, err := st.FeedByTokenHash("feed-of-k-0002"); err != nil {
		t.Errorf("feed of the other key: %v", err)
	}
}

// TestDeleteOfAMissingRowIsAnError checks a delete from a stale page names the
// missing row instead of reporting success: the operator must not believe a
// credential is gone when nothing was removed. The other rows stay, and the
// connection of no account is dropped.
func TestDeleteOfAMissingRowIsAnError(t *testing.T) {
	st, id := signedInStore(t)
	if _, err := st.CreateAPIKey("reader", "k-0001", false, &id); err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	h := New(st, nil, nil, nil)
	h.OnAccountDeleted(func(id int64) { t.Errorf("account %d was reported as deleted", id) })
	wantAccount, wantKey := accountNow(t, st, id), keyNow(t, st, "k-0001")
	for path, says := range map[string]string{
		"/accounts/999/delete": "no account with id 999",
		"/keys/999/delete":     "no API key with id 999",
	} {
		captureLog(t)
		if flash := flashOf(t, asA(h, path, url.Values{})); !strings.HasPrefix(flash, "err|") || !strings.Contains(flash, says) {
			t.Errorf("%s: flash %q, want an error that says %q", path, flash, says)
		}
	}
	if got := accountNow(t, st, id); !reflect.DeepEqual(got, wantAccount) {
		t.Errorf("account %+v after the refused deletes, want %+v", got, wantAccount)
	}
	if got := keyNow(t, st, "k-0001"); !reflect.DeepEqual(got, wantKey) {
		t.Errorf("key %+v after the refused deletes, want %+v", got, wantKey)
	}
}

// TestQueryIDRefreshReportsItsResult checks the Refresh button tells how many
// ids were read, and shows an error instead of a success when the refresh
// failed or is not available.
func TestQueryIDRefreshReportsItsResult(t *testing.T) {
	cases := []struct {
		name        string
		refresh     func() (int, error)
		flash, says string
	}{
		{"refreshed", func() (int, error) { return 916, nil }, "ok|", "916"},
		{"failed", func() (int, error) { return 0, errors.New("x.com timed out") }, "err|", "x.com timed out"},
		{"not available", nil, "err|", "not available"},
	}
	for _, c := range cases {
		st, _ := signedInStore(t)
		flash := flashOf(t, asA(New(st, c.refresh, nil, nil), "/query-ids/refresh", url.Values{}))
		if !strings.HasPrefix(flash, c.flash) || !strings.Contains(flash, c.says) {
			t.Errorf("%s: flash %q, want type %q naming %q", c.name, flash, c.flash, c.says)
		}
	}
}

// TestPanelActionsNeedASession checks a browser that is not signed in is sent to
// the sign-in page by every account, key and query-id action, and that none of
// them runs. The request carries a valid pre-session CSRF token, so only the
// session check can stop it.
func TestPanelActionsNeedASession(t *testing.T) {
	st, id := signedInStore(t)
	keyID, err := st.CreateAPIKey("reader", "k-0001", false, nil)
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	h := New(st,
		func() (int, error) { t.Error("the refresh ran"); return 0, nil },
		func(int64) (string, bool, error) { t.Error("the account test ran"); return "", false, nil }, nil)
	for _, path := range []string{
		"/accounts/" + idString(id) + "/toggle", "/accounts/" + idString(id) + "/test",
		"/keys/" + idString(keyID) + "/toggle", "/keys/" + idString(keyID) + "/delete", "/query-ids/refresh",
	} {
		rec := post(h, path, url.Values{"csrf": {preToken}}, &http.Cookie{Name: csrfCookie, Value: preToken})
		if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/admin/login" {
			t.Errorf("%s: status %d Location %q, want 302 to /admin/login", path, rec.Code, rec.Header().Get("Location"))
		}
	}
	if !accountNow(t, st, id).Enabled || !keyNow(t, st, "k-0001").Enabled {
		t.Error("a refused action changed the account or the key")
	}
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
