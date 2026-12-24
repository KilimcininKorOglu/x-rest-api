package xapi

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// mintFake is an x.com whose guest activation takes a second and gives the
// tokens "1", "2" and so on, or status when it is not 0.
type mintFake struct {
	tls_client.HttpClient
	mu     sync.Mutex
	mints  int
	status int
}

func (f *mintFake) Do(*http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.mints++
	body, status := fmt.Sprintf(`{"guest_token":"%d"}`, f.mints), http.StatusOK
	if f.status != 0 {
		status = f.status
	}
	f.mu.Unlock()
	time.Sleep(time.Second)
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// refuseFake is a mintFake that answers a read with the token "old" 401, each
// two seconds later than the one before, and a read with any other token 200.
type refuseFake struct {
	mintFake
	refused int
}

func (f *refuseFake) Do(req *http.Request) (*http.Response, error) {
	if req.URL.String() == guestActivateURL {
		return f.mintFake.Do(req)
	}
	status, body := http.StatusOK, `{"data":{}}`
	if req.Header["x-guest-token"][0] == "old" {
		f.mu.Lock()
		f.refused++
		wait := time.Duration(2*f.refused) * time.Second
		f.mu.Unlock()
		time.Sleep(wait)
		status, body = http.StatusUnauthorized, `{}`
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

// TestSlowRefusalKeepsTheNewGuestToken checks a refusal of the old token that
// arrives after another read replaced it leaves the new token in use.
func TestSlowRefusalKeepsTheNewGuestToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &refuseFake{}
		s := &Session{client: f, guestTok: "old", guestExp: time.Now().Add(guestTokenTTL)}
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() {
				if _, err := s.callGuest("UserByScreenName", map[string]any{"screen_name": "alice"}); err != nil {
					t.Errorf("read after the refusal: %v", err)
				}
			})
		}
		wg.Wait()
		if f.refused != 2 || f.mints != 1 || s.guestTok != "1" {
			t.Errorf("%d refusals, %d activations, token %q; want 2, 1 and the first new token", f.refused, f.mints, s.guestTok)
		}
	})
}

// askTogether asks for a guest token from n callers at the same time and
// returns what each got: the token, or "failed".
func askTogether(s *Session, n int) []string {
	got := make([]string, n)
	var wg sync.WaitGroup
	for i := range got {
		wg.Go(func() {
			tok, err := s.guestToken()
			if err != nil {
				tok = "failed"
			}
			got[i] = tok
		})
	}
	wg.Wait()
	return got
}

// TestGuestTokenIsMintedOnce checks callers that find no valid token at the same
// time share one activation and its result, that a failure is shared too but not
// kept, and that an old token is replaced by one mint.
func TestGuestTokenIsMintedOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &mintFake{status: http.StatusTooManyRequests}
		s := &Session{client: f}
		step := func(name, want string, mints int) {
			t.Helper()
			got := strings.Join(askTogether(s, 4), " ")
			if want = strings.TrimSpace(strings.Repeat(want+" ", 4)); got != want || f.mints != mints {
				t.Errorf("%s: callers got %q after %d activations, want %q after %d", name, got, f.mints, want, mints)
			}
		}
		step("refused", "failed", 1)
		f.status = 0
		step("first", "2", 2)
		step("kept", "2", 2)
		time.Sleep(guestTokenTTL)
		step("expired", "3", 3)
	})
}
