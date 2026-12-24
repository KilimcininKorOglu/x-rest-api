package admin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

// The rules come from the approved design: the 5th wrong password of an address
// starts a wait of 30 s that doubles up to 15 min, a wait answers 429 with
// Retry-After and does no password work, a right password clears the count, and
// so do 15 quiet minutes after a wait.

// signInFrom posts the sign-in form from a remote address. forwarded, when not
// empty, is an X-Forwarded-For header the client wrote.
func signInFrom(h *Handler, remote, forwarded, password string) *httptest.ResponseRecorder {
	req := postForm("/login", url.Values{"username": {"example_admin"}, "password": {password}, "csrf": {preToken}})
	req.AddCookie(&http.Cookie{Name: csrfCookie, Value: preToken})
	req.RemoteAddr = remote
	if forwarded != "" {
		req.Header.Set("X-Forwarded-For", forwarded)
	}
	rec := httptest.NewRecorder()
	h.Router().ServeHTTP(rec, req)
	return rec
}

const attacker = "203.0.113.7:4000"

// failSignIns sends n wrong passwords, each of which must be checked and
// refused as wrong.
func failSignIns(t *testing.T, h *Handler, remote string, n int) {
	t.Helper()
	for i := range n {
		if rec := signInFrom(h, remote, "", "guess"); rec.Code != http.StatusFound || signsIn(rec) {
			t.Fatalf("wrong password %d from %s: status %d, want a redirect back to the form", i+1, remote, rec.Code)
		}
	}
}

// wantWait checks a reply is a 429 that names the wait and starts no session.
func wantWait(t *testing.T, name string, rec *httptest.ResponseRecorder, wait time.Duration) {
	t.Helper()
	want := strconv.Itoa(int(wait.Seconds()))
	if got := rec.Header().Get("Retry-After"); rec.Code != http.StatusTooManyRequests || got != want || signsIn(rec) {
		t.Fatalf("%s: status %d, Retry-After %q; want 429 and %s with no session", name, rec.Code, got, want)
	}
}

// countCompares counts the passwords the panel checks against a hash.
func countCompares(t *testing.T) *atomic.Int64 {
	t.Helper()
	var n atomic.Int64
	compare := comparePassword
	comparePassword = func(hash, password []byte) error {
		n.Add(1)
		return compare(hash, password)
	}
	t.Cleanup(func() { comparePassword = compare })
	return &n
}

// TestWrongPasswordsMustWaitLonger checks the waits in their order, that the
// right password does not pass during one, and that no wait does password work.
// The long tail checks a patient attacker never gets a shorter wait.
func TestWrongPasswordsMustWaitLonger(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := passwordStore(t, openStore(t))
		compares := countCompares(t)
		failSignIns(t, h, attacker, 4)
		waits := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute}
		for range 70 {
			waits = append(waits, 15*time.Minute)
		}
		for i, wait := range waits {
			failSignIns(t, h, attacker, 1)
			wantWait(t, "right password in a wait", signInFrom(h, attacker, "", oldPassword), wait)
			if n := compares.Load(); n != int64(5+i) {
				t.Fatalf("%d passwords checked, want %d: a wait must check none", n, 5+i)
			}
			time.Sleep(wait)
		}
		if rec := signInFrom(h, attacker, "", oldPassword); !signsIn(rec) {
			t.Errorf("right password after the wait: status %d, want a session", rec.Code)
		}
	})
}

// TestRightPasswordClearsTheCount checks an owner who mistypes now and then
// never has to wait.
func TestRightPasswordClearsTheCount(t *testing.T) {
	h := passwordStore(t, openStore(t))
	for range 3 {
		failSignIns(t, h, attacker, 4)
		if rec := signInFrom(h, attacker, "", oldPassword); !signsIn(rec) {
			t.Fatalf("right password after 4 wrong ones: status %d, want a session", rec.Code)
		}
	}
}

// TestCountIsForgottenAfterAQuietTime checks the count lasts until 15 minutes
// after the wait, and no longer.
func TestCountIsForgottenAfterAQuietTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := passwordStore(t, openStore(t))
		failSignIns(t, h, attacker, 5)
		time.Sleep(30*time.Second + 15*time.Minute - time.Second)
		failSignIns(t, h, attacker, 1)
		wantWait(t, "a second too early", signInFrom(h, attacker, "", oldPassword), time.Minute)

		time.Sleep(time.Minute + 15*time.Minute)
		failSignIns(t, h, attacker, 5)
		wantWait(t, "a new count", signInFrom(h, attacker, "", oldPassword), 30*time.Second)
	})
}

// TestParallelGuessesAreCounted checks guesses sent at the same time get no
// more than the five checks they get one after another.
func TestParallelGuessesAreCounted(t *testing.T) {
	h := passwordStore(t, openStore(t))
	compares := countCompares(t)
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() { signInFrom(h, attacker, "", "guess") })
	}
	wg.Wait()
	if n := compares.Load(); n != 5 {
		t.Errorf("%d of 50 parallel guesses were checked, want 5", n)
	}
}

// TestWaitHoldsForOneClient checks who shares a wait: an IPv6 customer has a
// whole /64, an IPv4 address may arrive in its IPv6 form, and a header the
// client writes changes nothing.
func TestWaitHoldsForOneClient(t *testing.T) {
	cases := []struct {
		name, from, next, forwarded string
		waits                       bool
	}{
		{"other port", attacker, "203.0.113.7:4001", "", true},
		{"written header", attacker, attacker, "198.51.100.1", true},
		{"other IPv4 address", attacker, "203.0.113.8:4000", "", false},
		{"same IPv6 /64", "[2001:db8:0:1::1]:4000", "[2001:db8:0:1:ffff::2]:4000", "", true},
		{"next IPv6 /64", "[2001:db8:0:1::1]:4000", "[2001:db8:0:2::1]:4000", "", false},
		{"IPv4 in IPv6 form", attacker, "[::ffff:203.0.113.7]:4000", "", true},
		{"other IPv4 in IPv6 form", "[::ffff:203.0.113.7]:4000", "[::ffff:203.0.113.8]:4000", "", false},
		{"no address", "", "", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := passwordStore(t, openStore(t))
			failSignIns(t, h, c.from, 5)
			rec := signInFrom(h, c.next, c.forwarded, oldPassword)
			if waits := rec.Code == http.StatusTooManyRequests; waits != c.waits || signsIn(rec) == c.waits {
				t.Errorf("status %d, signed in %v; want a wait: %v", rec.Code, signsIn(rec), c.waits)
			}
		})
	}
}

// TestPasswordFormSharesTheWait checks a stolen session cannot be used to guess
// the current password, and that a refused change keeps the password and the
// sessions.
func TestPasswordFormSharesTheWait(t *testing.T) {
	st := openStore(t)
	h := passwordStore(t, st)
	for range 5 {
		if rec := asA(h, "/password", changeForm("guess", "new password", "new password")); rec.Code != http.StatusFound {
			t.Fatalf("wrong current password: status %d, want a redirect with an error", rec.Code)
		}
	}
	compares := countCompares(t)
	rec := asA(h, "/password", changeForm(oldPassword, "new password", "new password"))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || compares.Load() != 0 {
		t.Errorf("status %d, Retry-After %q, %d checks; want 429 with a wait and none", rec.Code, rec.Header().Get("Retry-After"), compares.Load())
	}
	if canSignIn(h, oldPassword) {
		t.Error("the sign-in form does not share the wait of the password form")
	}
	wantSession(t, st, "A", sessionA, true)
	wantSession(t, st, "B", sessionB, true)
	if rec := signInFrom(h, attacker, "", oldPassword); !signsIn(rec) {
		t.Errorf("old password from another address: status %d, want a session", rec.Code)
	}
}

// TestTyposInANewPasswordCostNothing checks only the current password counts: an
// owner who types it right may get the new one wrong any number of times.
func TestTyposInANewPasswordCostNothing(t *testing.T) {
	h := passwordStore(t, openStore(t))
	for i := range 8 {
		rec := asA(h, "/password", changeForm(oldPassword, "new password", "new passwort"))
		if rec.Code != http.StatusFound || !strings.HasPrefix(flashOf(t, rec), "err|") {
			t.Fatalf("typo %d: status %d, want a redirect with an error", i+1, rec.Code)
		}
	}
}
