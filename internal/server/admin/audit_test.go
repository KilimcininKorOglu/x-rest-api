package admin

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/store"
)

// The expected behavior comes from the approved plan: every action in the panel
// leaves one row with the admin, the address, the target and the old and new
// value, no secret is ever in it, and a change that cannot be recorded does not
// happen.

// auditRig is a panel with one row of everything an action can change. Every
// secret in it holds the word "secret".
type auditRig struct {
	h    *Handler
	st   *store.Store
	path string
}

func newAuditRig(t *testing.T) auditRig {
	t.Helper()
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("store.Close: %v", err)
		}
	})
	h := passwordStore(t, st)
	h.refresh = func() (int, error) { return 916, nil }
	h.probe = func(int64) (string, bool, error) { return "carol", false, nil }
	h.verify = func(string, string, string) (string, error) { return "bob", nil }
	accID, err := st.CreateAccount("alice", "secret-at", "secret-ct0", true)
	if err != nil {
		t.Fatalf("CreateAccount: %v", err)
	}
	keyID, err := st.CreateAPIKey("reader", "secret-key", false, &accID)
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	if _, err := st.CreateFeed(keyID, "secret-hash", "user", "example_user", 20); err != nil {
		t.Fatalf("CreateFeed: %v", err)
	}
	rig := auditRig{h: h, st: st, path: path}
	if flash := flashOf(t, asA(h, "/settings", url.Values{"proxy": {"http://u:secret-1@proxy.example.com:8080"}})); !strings.HasPrefix(flash, "ok|") {
		t.Fatalf("settings flash %q", flash)
	}
	return rig
}

// raw runs fn on a connection of its own to the rig's database.
func (g auditRig) raw(t *testing.T, fn func(*sql.DB) error) {
	t.Helper()
	db, err := sql.Open("sqlite", g.path)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	if err := errors.Join(fn(db), db.Close()); err != nil {
		t.Fatalf("raw database: %v", err)
	}
}

// state returns every row an action could change.
func (g auditRig) state(t *testing.T) string {
	t.Helper()
	var out strings.Builder
	g.raw(t, func(db *sql.DB) error {
		for _, q := range []string{
			`SELECT id || label || auth_token || ct0 || enabled || proxy FROM accounts`,
			`SELECT id || name || key || enabled || can_write || ifnull(bound_account_id, '-') FROM api_keys`,
			`SELECT id || target FROM feeds`, `SELECT key || '=' || value FROM settings`,
			`SELECT username || password_hash FROM admin_users`, `SELECT id FROM admin_sessions`,
		} {
			var rows sql.NullString
			if err := db.QueryRow(`SELECT group_concat(v, char(10)) FROM (` + strings.Replace(q, " FROM", " AS v FROM", 1) + ` ORDER BY 1)`).Scan(&rows); err != nil {
				return err
			}
			fmt.Fprintln(&out, rows.String)
		}
		return nil
	})
	return out.String()
}

// auditCase is one POST of the panel and the rows it must leave, oldest first,
// each as action|target|old|new.
type auditCase struct {
	path string
	form url.Values
	want []string
}

const newProxy = "http://u:secret-2@other.example.com:8080"

// auditCases maps every state-changing route to its case.
var auditCases = map[string]auditCase{
	"/accounts": {
		"/accounts", url.Values{"auth_token": {"secret-at2"}, "ct0": {"secret-ct2"}, "proxy": {newProxy}, "enabled": {"on"}},
		[]string{"account added|@bob||enabled, http://other.example.com:8080"},
	},
	"/accounts/{id}/toggle": {"/accounts/1/toggle", url.Values{}, []string{"account disabled|@alice|enabled|disabled"}},
	"/accounts/{id}/test": {
		"/accounts/1/test", url.Values{},
		[]string{"cookies tested|@alice||valid", "account renamed|@alice|@alice|@carol"},
	},
	"/accounts/{id}/proxy": {
		"/accounts/1/proxy", url.Values{"proxy": {newProxy}},
		[]string{"account proxy changed|@alice|Settings proxy|http://other.example.com:8080"},
	},
	"/accounts/{id}/delete": {
		"/accounts/1/delete", url.Values{},
		[]string{"account deleted|@alice||", "API key disabled|reader|enabled|disabled"},
	},
	"/keys": {
		"/keys", url.Values{"name": {"writer"}, "can_write": {"on"}, "bound_account_id": {"1"}},
		[]string{"API key created|writer||read and write, bound to @alice"},
	},
	"/keys/{id}/toggle":  {"/keys/1/toggle", url.Values{}, []string{"API key disabled|reader|enabled|disabled"}},
	"/keys/{id}/delete":  {"/keys/1/delete", url.Values{}, []string{"API key deleted|reader|enabled|"}},
	"/feeds/{id}/delete": {"/feeds/1/delete", url.Values{}, []string{"feed deleted|user example_user|API key reader|"}},
	"/query-ids/refresh": {"/query-ids/refresh", url.Values{}, []string{"query IDs refreshed|||916 query IDs"}},
	"/settings": {
		"/settings", url.Values{"enable_writes": {"on"}, "proxy": {newProxy}},
		[]string{"setting changed|enable_writes|false|true", "setting changed|proxy|http://proxy.example.com:8080|http://other.example.com:8080"},
	},
	"/password": {
		"/password", changeForm(oldPassword, "secret-new", "secret-new"),
		[]string{"password changed|example_admin||"},
	},
	"/sessions/end": {"/sessions/end", url.Values{}, []string{"other sessions signed out|example_admin||"}},
}

// unrecorded are the POST routes that run without a session.
var unrecorded = []string{"/setup", "/login", "/logout"}

// TestEveryPanelPostHasAnAuditCase checks a new POST route cannot be added
// without a case that says what it records.
func TestEveryPanelPostHasAnAuditCase(t *testing.T) {
	router, ok := New(openStore(t), nil, nil, nil).Router().(chi.Routes)
	if !ok {
		t.Fatal("the panel router is no chi router")
	}
	seen := 0
	err := chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if method != http.MethodPost || strings.HasPrefix(route, "/static/") || slices.Contains(unrecorded, route) {
			return nil
		}
		seen++
		if _, ok := auditCases[route]; !ok {
			t.Errorf("POST %s has no audit case", route)
		}
		return nil
	})
	if err != nil || seen != len(auditCases) {
		t.Errorf("walked %d routes, err %v; want the %d of auditCases", seen, err, len(auditCases))
	}
}

// TestPanelActionsAreRecorded checks what each action records, and that no
// secret of the form, the database or the session is in any column.
func TestPanelActionsAreRecorded(t *testing.T) {
	for route, c := range auditCases {
		t.Run(route, func(t *testing.T) {
			g := newAuditRig(t)
			before, err := g.st.CountAudit()
			if err != nil {
				t.Fatalf("CountAudit: %v", err)
			}
			rec := asA(g.h, c.path, c.form)
			rows, err := g.st.ListAudit(100, 0)
			if err != nil {
				t.Fatalf("ListAudit: %v", err)
			}
			if got := auditLines(t, rows[:len(rows)-before]); !slices.Equal(got, c.want) {
				t.Errorf("rows %q, want %q", got, c.want)
			}
			secrets := []string{"secret", oldPassword, sessionA, sessionB}
			for _, ck := range rec.Result().Cookies() {
				if ck.Name == "newkey" || ck.Name == sessionCookie {
					secrets = append(secrets, ck.Value)
				}
			}
			wantNoSecret(t, fmt.Sprintf("%+v", rows), secrets)
		})
	}
}

// auditLines returns the rows, oldest first, in the form of auditCase.want. It
// checks that each names the admin, the client address and the time.
func auditLines(t *testing.T, rows []store.AuditEntry) []string {
	t.Helper()
	var out []string
	for _, e := range slices.Backward(rows) {
		out = append(out, strings.Join([]string{e.Action, e.Target, e.OldValue, e.NewValue}, "|"))
		if e.Admin != "example_admin" || e.RemoteIP != "192.0.2.1" || e.TS.IsZero() {
			t.Errorf("row %+v, want the admin, the client address and the time", e)
		}
	}
	return out
}

func wantNoSecret(t *testing.T, dump string, secrets []string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(dump, s) {
			t.Errorf("the audit log holds %q: %s", s, dump)
		}
	}
}

// TestAnUnrecordedChangeDoesNotHappen checks each action changes nothing and
// reports no success when its audit row cannot be written.
func TestAnUnrecordedChangeDoesNotHappen(t *testing.T) {
	for route, c := range auditCases {
		t.Run(route, func(t *testing.T) {
			captureLog(t)
			g := newAuditRig(t)
			g.raw(t, func(db *sql.DB) error {
				_, err := db.Exec(`CREATE TRIGGER no_audit BEFORE INSERT ON audit_log BEGIN SELECT RAISE(ABORT, 'disk full'); END`)
				return err
			})
			before := g.state(t)

			rec := asA(g.h, c.path, c.form)

			if after := g.state(t); after != before {
				t.Errorf("state after the refused action:\n%s\nwant:\n%s", after, before)
			}
			for _, ck := range rec.Result().Cookies() {
				if (ck.Name == "flash" && strings.HasPrefix(ck.Value, "ok|")) || ck.Name == "newkey" {
					t.Errorf("the refused action set the cookie %s=%s", ck.Name, ck.Value)
				}
			}
		})
	}
}

// TestAuditPageShowsNewestFirst checks the page lists 50 rows from the newest
// on, and an out-of-range page number shows the last page.
func TestAuditPageShowsNewestFirst(t *testing.T) {
	st, _ := signedInStore(t)
	for i := range 60 {
		if err := st.RecordAudit(store.AuditEntry{Admin: "example_admin", Action: "account added", Target: fmt.Sprintf("@user%02d", i)}); err != nil {
			t.Fatalf("RecordAudit: %v", err)
		}
	}
	h := New(st, nil, nil, nil)
	cookie := &http.Cookie{Name: sessionCookie, Value: sessionA}
	for path, want := range map[string][2]string{
		"/audit": {"@user59", "@user09"}, "/audit?page=2": {"@user09", "@user10"}, "/audit?page=999": {"@user00", "@user10"},
	} {
		body := get(h, path, cookie, nil).Body.String()
		if !strings.Contains(body, want[0]) || strings.Contains(body, want[1]) {
			t.Errorf("%s: want %s on the page and %s not", path, want[0], want[1])
		}
	}
}
