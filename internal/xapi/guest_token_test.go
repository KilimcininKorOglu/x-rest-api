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
