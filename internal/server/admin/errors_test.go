package admin

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

// The expected behavior comes from the OWASP Error Handling Cheat Sheet: an
// unexpected failure gives a generic reply, and its detail stays in the log. A
// mistake of the operator gets a sentence that names it.

// internalWords appear only in text of the database, the template engine and
// the standard library.
var internalWords = []string{"sql", "database is closed", "constraint", "UNIQUE", "FOREIGN KEY", "template", "accounts.", "cookie not present"}

// wantNoInternals fails when a text the browser gets holds internal words.
func wantNoInternals(t *testing.T, name, text string) {
	t.Helper()
	for _, word := range internalWords {
		if strings.Contains(text, word) {
			t.Errorf("%s: the browser got %q, which holds %q", name, text, word)
		}
	}
}

// brokenHandler is a panel whose database fails every query, with an x.com that
// answers.
func brokenHandler(t *testing.T) *Handler {
	t.Helper()
	storage := fmt.Errorf("%w: sql: database is closed", store.ErrStorage)
	return New(closedStore(t),
		func() (int, error) { return 0, storage },
		func(int64) (string, bool, error) { return "", false, storage },
		func(string, string, string) (string, error) { return "alice", nil })
}

// TestFailedPageHidesTheCause checks a page the server cannot build answers 500
// with a sentence and without the database's or the template engine's text.
func TestFailedPageHidesTheCause(t *testing.T) {
	h := brokenHandler(t)
	pages := map[string]http.HandlerFunc{
		"sign-in check": h.Router().ServeHTTP,
		"dashboard":     h.dashboard,
		"settings":      h.settingsPage,
		"setup":         h.setupForm,
		"logout":        h.logout,
		"template":      func(w http.ResponseWriter, r *http.Request) { h.render(w, r, "no-such-page", nil) },
		"partial":       func(w http.ResponseWriter, r *http.Request) { h.renderPartial(w, r, "logs", "no-such-part", nil) },
	}
	for name, page := range pages {
		captureLog(t)
		req := httptest.NewRequest(http.MethodGet, "/accounts", nil)
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: sessionA})
		rec := httptest.NewRecorder()
		page(rec, req)
		body := strings.TrimSpace(rec.Body.String())
		if rec.Code != http.StatusInternalServerError || body == "" {
			t.Errorf("%s: status %d body %q, want 500 with a sentence", name, rec.Code, body)
		}
		wantNoInternals(t, name, body)
	}
}

// TestFailedActionHidesTheCause checks an action whose database statement
// fails, also inside the account test and the queryId refresh, shows an error
// without the database's text.
func TestFailedActionHidesTheCause(t *testing.T) {
	h := brokenHandler(t)
	form := url.Values{"auth_token": {"at"}, "ct0": {"ct0"}, "name": {"reader"}}
	for name, serve := range map[string]http.HandlerFunc{
		"account add": h.accountCreate, "account toggle": h.accountToggle, "account proxy": h.accountProxy,
		"account test": h.accountTest, "account delete": h.accountDelete,
		"key create": h.keyCreate, "key toggle": h.keyToggle, "key delete": h.keyDelete,
		"feed delete": h.feedDelete, "refresh": h.queryIDsRefresh, "settings": h.settingsSave,
		"password": h.passwordChange,
	} {
		captureLog(t)
		rec := httptest.NewRecorder()
		serve(rec, withID(postForm("/", form), "7"))
		flash := flashOf(t, rec)
		if !strings.HasPrefix(flash, "err|") {
			t.Errorf("%s: flash %q, want an err flash", name, flash)
		}
		wantNoInternals(t, name, flash)
	}
}

// TestRenameFailureHidesTheCause checks an account test that passes but cannot
// store the new label says so without the database's text.
func TestRenameFailureHidesTheCause(t *testing.T) {
	logged := captureLog(t)
	g := newAuditRig(t)
	g.raw(t, func(db *sql.DB) error {
		_, err := db.Exec(`CREATE TRIGGER no_rename BEFORE UPDATE OF label ON accounts BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
		return err
	})
	flash := flashOf(t, asA(g.h, "/accounts/1/test", url.Values{}))
	if !strings.Contains(flash, "label unchanged") || strings.Contains(flash, "disk full") {
		t.Errorf("flash %q, want it to say the label did not change, without the cause", flash)
	}
	wantNoInternals(t, "rename", flash)
	if got := logged.String(); !strings.Contains(got, "/accounts/1/test: ") || !strings.Contains(got, "disk full") {
		t.Errorf("log %q, want a line with the request and the cause", got)
	}
}

// TestOperatorMistakeIsNamed checks an action on a row that does not exist, or
// one that repeats an account, names the mistake and changes nothing.
func TestOperatorMistakeIsNamed(t *testing.T) {
	st, id := signedInStore(t)
	other, err := st.CreateAccount("other_user", "at-0002", "ct0-0002", true)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	h := New(st, nil,
		func(int64) (string, bool, error) { return "example_user", false, nil },
		func(string, string, string) (string, error) { return "example_user", nil })
	before := []store.Account{accountNow(t, st, id), accountNow(t, st, other)}
	for _, c := range []struct {
		path string
		form url.Values
		says string
	}{
		{"/accounts/999/toggle", url.Values{}, "no account with id 999"},
		{"/accounts/999/proxy", url.Values{}, "no account with id 999"},
		{"/feeds/999/delete", url.Values{}, "no feed with id 999"},
		{"/accounts", url.Values{"auth_token": {"at"}, "ct0": {"ct0"}}, "account @example_user already exists"},
		{"/accounts/" + idString(other) + "/test", url.Values{}, "account @example_user already exists"},
		{"/keys", url.Values{"name": {"reader"}, "bound_account_id": {"999"}}, "no such bound account"},
	} {
		captureLog(t)
		flash := flashOf(t, asA(h, c.path, c.form))
		if !strings.Contains(flash, c.says) {
			t.Errorf("%s: flash %q, want it to say %q", c.path, flash, c.says)
		}
		wantNoInternals(t, c.path, flash)
	}
	after, err := st.ListAccounts()
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	keys, err := st.ListAPIKeys()
	if err != nil {
		t.Fatalf("ListAPIKeys: %v", err)
	}
	if !reflect.DeepEqual(after, before) || len(keys) != 0 {
		t.Errorf("accounts %+v and keys %+v after refused actions, want %+v and no key", after, keys, before)
	}
}

// TestUnknownAccountTestIsNamed checks the test of an account that is gone
// names its id, although the probe reports it as a failed read.
func TestUnknownAccountTestIsNamed(t *testing.T) {
	st, _ := signedInStore(t)
	captureLog(t)
	h := New(st, nil, func(id int64) (string, bool, error) {
		_, err := st.GetAccount(id)
		return "", false, errors.Join(store.ErrStorage, err)
	}, nil)
	flash := flashOf(t, asA(h, "/accounts/999/test", url.Values{}))
	if !strings.Contains(flash, "no account with id 999") {
		t.Errorf("flash %q, want it to name the missing account", flash)
	}
}
