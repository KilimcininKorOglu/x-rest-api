package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"x-rest-api/internal/store"
)

const secretProxy = "socks5://alice:secret@proxy.example.com:1080"

// recordVerify is a cookie check that records the proxy it was asked to use
// and answers with a fixed handle.
type recordVerify struct {
	calls int
	proxy string
}

func (v *recordVerify) verify(_, _, proxy string) (string, error) {
	v.calls++
	v.proxy = proxy
	return "alice", nil
}

// onlyAccount returns the single account in the store.
func onlyAccount(t *testing.T, st *store.Store) store.Account {
	t.Helper()
	accs, err := st.ListAccounts()
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if len(accs) != 1 {
		t.Fatalf("accounts = %d, want 1", len(accs))
	}
	return accs[0]
}

// TestAccountCreateUsesItsProxy checks an account added with a proxy has its
// cookies checked through that proxy and is stored with it.
func TestAccountCreateUsesItsProxy(t *testing.T) {
	st := openStore(t)
	v := &recordVerify{}
	rec := httptest.NewRecorder()

	New(st, nil, nil, v.verify).accountCreate(rec, postForm("/accounts",
		url.Values{"auth_token": {"at"}, "ct0": {"ct"}, "proxy": {" " + secretProxy + " "}}))

	if v.proxy != secretProxy {
		t.Errorf("cookie check proxy = %q, want %q", v.proxy, secretProxy)
	}
	if got := onlyAccount(t, st).Proxy; got != secretProxy {
		t.Errorf("stored proxy = %q, want %q", got, secretProxy)
	}
}

// TestAccountCreateRejectsBadProxy checks a proxy the client cannot dial adds
// no account and never sends the cookies to x.com, through any address.
func TestAccountCreateRejectsBadProxy(t *testing.T) {
	st := openStore(t)
	v := &recordVerify{}
	rec := httptest.NewRecorder()

	New(st, nil, nil, v.verify).accountCreate(rec, postForm("/accounts",
		url.Values{"auth_token": {"at"}, "ct0": {"ct"}, "proxy": {"alice:secret@proxy.example.com:1080"}}))

	flash := flashOf(t, rec)
	if !strings.HasPrefix(flash, "err|") || strings.Contains(flash, "secret") {
		t.Errorf("flash = %q, want an err flash without the password", flash)
	}
	if v.calls != 0 {
		t.Errorf("cookie check ran %d times, want 0", v.calls)
	}
	accs, err := st.ListAccounts()
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	if len(accs) != 0 {
		t.Errorf("accounts after the refused add = %d, want 0", len(accs))
	}
}

// postProxy sends the per-account proxy form for account id.
func postProxy(h *Handler, id, proxy string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.accountProxy(rec, withID(postForm("/accounts/"+id+"/proxy", url.Values{"proxy": {proxy}}), id))
	return rec
}

func idString(id int64) string { return strconv.FormatInt(id, 10) }

// TestAccountProxySetsAndClears checks the per-account form stores a proxy,
// answers without the password, and an empty value goes back to the Settings
// proxy.
func TestAccountProxySetsAndClears(t *testing.T) {
	st, id := signedInStore(t)
	h := New(st, nil, nil, nil)
	sid := onlyAccount(t, st)

	flash := flashOf(t, postProxy(h, idString(id), secretProxy))
	if !strings.HasPrefix(flash, "ok|") || strings.Contains(flash, "secret") || strings.Contains(flash, "alice") {
		t.Errorf("flash = %q, want an ok flash without the user name and password", flash)
	}
	if got := onlyAccount(t, st).Proxy; got != secretProxy {
		t.Errorf("stored proxy = %q, want %q", got, secretProxy)
	}
	postProxy(h, idString(id), "")
	if got := onlyAccount(t, st); got.Proxy != "" || got.AuthToken != sid.AuthToken {
		t.Errorf("after clearing: proxy %q, auth_token changed %v; want empty and unchanged", got.Proxy, got.AuthToken != sid.AuthToken)
	}
}

// TestAccountProxyRejectsBadProxy checks a proxy the client cannot dial keeps
// the stored one and the flash does not repeat the password.
func TestAccountProxyRejectsBadProxy(t *testing.T) {
	st, id := signedInStore(t)
	if err := st.SetAccountProxy(id, secretProxy); err != nil {
		t.Fatalf("SetAccountProxy: %v", err)
	}
	for _, bad := range []string{"bad", "ftp://bob:hunter2@proxy.example.com:21", "http://bob:hunter2@%zz"} {
		flash := flashOf(t, postProxy(New(st, nil, nil, nil), idString(id), bad))
		if !strings.HasPrefix(flash, "err|") || strings.Contains(flash, "hunter2") {
			t.Errorf("%s: flash = %q, want an err flash without the password", bad, flash)
		}
		if got := onlyAccount(t, st).Proxy; got != secretProxy {
			t.Errorf("%s: stored proxy = %q after the refused save, want %q", bad, got, secretProxy)
		}
	}
}

// TestAccountProxyRejectsUnknownAccount checks the form for an account that
// does not exist answers with an error, not a success.
func TestAccountProxyRejectsUnknownAccount(t *testing.T) {
	st, _ := signedInStore(t)
	if flash := flashOf(t, postProxy(New(st, nil, nil, nil), "999", secretProxy)); !strings.HasPrefix(flash, "err|") {
		t.Errorf("flash = %q, want an err flash", flash)
	}
	if got := onlyAccount(t, st).Proxy; got != "" {
		t.Errorf("stored proxy = %q, want empty", got)
	}
}

// TestAddAccountFormExplainsCookieCopy checks the add form tells where a
// browser keeps the two cookies, because x.com refuses a password sign-in
// from the server and the cookies are the only way to add an account.
func TestAddAccountFormExplainsCookieCopy(t *testing.T) {
	st, _ := signedInStore(t)
	body := get(New(st, nil, nil, nil), "/accounts", &http.Cookie{Name: sessionCookie, Value: sessionA}, nil).Body.String()
	start := strings.Index(body, `<section id="add"`)
	end := strings.Index(body[max(start, 0):], "</section>")
	if start < 0 || end < 0 {
		t.Fatal("accounts page has no add section")
	}
	add := body[start : start+end]
	for _, want := range []string{"developer tools", "Cookies", "https://x.com", "auth_token and ct0", "password"} {
		if !strings.Contains(add, want) {
			t.Errorf("add form help lacks %q", want)
		}
	}
}

// TestAccountsPageHidesProxyPassword checks the accounts page names the
// account's proxy host but never its user name or password.
func TestAccountsPageHidesProxyPassword(t *testing.T) {
	st, id := signedInStore(t)
	if err := st.SetAccountProxy(id, secretProxy); err != nil {
		t.Fatalf("SetAccountProxy: %v", err)
	}
	body := get(New(st, nil, nil, nil), "/accounts", &http.Cookie{Name: sessionCookie, Value: sessionA}, nil).Body.String()
	if !strings.Contains(body, "socks5://proxy.example.com:1080") {
		t.Error("accounts page does not name the account's proxy")
	}
	if strings.Contains(body, "secret") || strings.Contains(body, "alice:") {
		t.Error("accounts page shows the proxy user name or password")
	}
}
