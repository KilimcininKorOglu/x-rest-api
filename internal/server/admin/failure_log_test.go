package admin

import (
	"bytes"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// captureLog returns what the log package writes until the test ends.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return &buf
}

// secretForm fills every secret field a panel form has.
var secretForm = url.Values{
	"auth_token": {"secret-auth"}, "ct0": {"secret-ct0"}, "name": {"reader"},
	"current_password": {"secret-old"}, "password": {"secret-new"}, "password2": {"secret-new"},
	"setup_code": {"secret-code"}, "proxy": {secretProxy},
}

// TestAdminFailuresReachTheLog checks a failure the panel shows in the browser
// also leaves a log line that names the request, its target id included, and
// the cause: the flash is gone after one page view. No line holds a submitted
// secret.
func TestAdminFailuresReachTheLog(t *testing.T) {
	const dbGone = "database is closed"
	down := func() (int, error) { return 0, errors.New("home page unavailable") }
	probe := func(disabled bool) func(int64) (string, bool, error) {
		return func(int64) (string, bool, error) { return "", disabled, errors.New("x.com code 32") }
	}
	verify := func(string, string, string) (string, error) { return "", errors.New("x.com is unreachable") }

	broken := New(closedStore(t), down, probe(false), verify)
	st, accID := signedInStore(t)
	account := idString(accID)
	testPath := "/admin/accounts/" + account + "/test"
	expired := New(st, down, probe(false), verify)
	banned := New(st, down, probe(true), verify)
	cases := []struct {
		name, method, path, id string
		serve                  http.HandlerFunc
		cause                  string
	}{
		{"sign-in check", http.MethodGet, "/accounts", "", broken.Router().ServeHTTP, dbGone},
		{"setup page", http.MethodGet, "/admin/setup", "", broken.setupForm, dbGone},
		{"page", http.MethodGet, "/admin/accounts", "", broken.accountsPage, dbGone},
		{"partial", http.MethodGet, "/admin/railmap", "", broken.railmapPartial, dbGone},
		{"action on a row", http.MethodPost, "/admin/accounts/7/delete", "7", broken.accountDelete, dbGone},
		{"account add", http.MethodPost, "/admin/accounts", "", broken.accountCreate, "x.com is unreachable"},
		{"account test", http.MethodPost, testPath, account, expired.accountTest, "x.com code 32"},
		{"account test that disables", http.MethodPost, testPath, account, banned.accountTest, "x.com code 32"},
		{"account test without a database", http.MethodPost, "/admin/accounts/7/test", "7", broken.accountTest, dbGone},
		{"key create", http.MethodPost, "/admin/keys", "", broken.keyCreate, dbGone},
		{"queryId refresh", http.MethodPost, "/admin/query-ids/refresh", "", broken.queryIDsRefresh, "home page unavailable"},
		{"settings", http.MethodPost, "/admin/settings", "", broken.settingsSave, dbGone},
		{"password change", http.MethodPost, "/admin/password", "", broken.passwordChange, "cookie"},
		{"template", http.MethodGet, "/admin/feeds", "", func(w http.ResponseWriter, r *http.Request) {
			broken.render(w, r, "no-such-page", nil)
		}, "no-such-page"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			logged := captureLog(t)
			req := postForm(c.path, secretForm)
			req.Method = c.method
			if c.id != "" {
				req = withID(req, c.id)
			}
			c.serve(httptest.NewRecorder(), req)
			got := logged.String()
			if !strings.Contains(got, c.method+" "+c.path+": ") || !strings.Contains(got, c.cause) {
				t.Errorf("log %q, want a line with %s %s and %q", got, c.method, c.path, c.cause)
			}
			if strings.Contains(got, "secret") {
				t.Errorf("log %q holds a submitted secret", got)
			}
		})
	}
}
