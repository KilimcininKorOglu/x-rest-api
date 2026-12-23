package admin

import (
	"net/http"
	"net/url"
	"slices"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

// comparedCosts records the bcrypt cost of every hash the sign-in form checks a
// password against, and keeps the real comparison.
func comparedCosts(t *testing.T) *[]int {
	t.Helper()
	var costs []int
	compare := comparePassword
	comparePassword = func(hash, password []byte) error {
		cost, err := bcrypt.Cost(hash)
		if err != nil {
			t.Errorf("a password is checked against %q, which costs no work: %v", hash, err)
		}
		costs = append(costs, cost)
		return compare(hash, password)
	}
	t.Cleanup(func() { comparePassword = compare })
	return &costs
}

// TestUnknownUsernameCostsTheSameWork checks a sign-in with an unknown username
// does the same bcrypt work as one with a wrong password, and gets the same
// answer (OWASP Authentication Cheat Sheet): the time of the reply would tell
// which usernames exist.
func TestUnknownUsernameCostsTheSameWork(t *testing.T) {
	st := openStore(t)
	hash, err := bcrypt.GenerateFromPassword([]byte(oldPassword), bcrypt.DefaultCost)
	if err != nil {
		t.Fatalf("bcrypt: %v", err)
	}
	addAdmin(t, st, string(hash))
	h := New(st, nil, nil, nil)
	costs := comparedCosts(t)

	var knownFlash string
	for _, username := range []string{"example_admin", "nobody", ""} {
		*costs = nil
		form := url.Values{"username": {username}, "password": {"wrong password"}, "csrf": {preToken}}
		rec := post(h, "/login", form, &http.Cookie{Name: csrfCookie, Value: preToken})
		if !slices.Equal(*costs, []int{bcrypt.DefaultCost}) {
			t.Errorf("username %q: bcrypt costs %v, want one comparison of cost %d", username, *costs, bcrypt.DefaultCost)
		}
		if signsIn(rec) || rec.Code != http.StatusFound || rec.Header().Get("Location") != "/admin/login" {
			t.Errorf("username %q: status %d Location %q, want 302 to /admin/login and no session",
				username, rec.Code, rec.Header().Get("Location"))
		}
		if username == "example_admin" {
			knownFlash = flashOf(t, rec)
		}
		if got := flashOf(t, rec); got != knownFlash {
			t.Errorf("username %q: flash %q, want the one of a wrong password, %q", username, got, knownFlash)
		}
	}
}
