package admin

import (
	"fmt"
	"sync"
	"testing"
)

// TestConcurrentSetupCreatesOneAdmin checks setup requests that arrive together
// with the right code create one admin and sign one caller in: a second admin
// would be an account the operator does not know of, with full access to the
// panel.
func TestConcurrentSetupCreatesOneAdmin(t *testing.T) {
	const requests = 8
	st := openStore(t)
	h := New(st, nil, nil, nil)
	code, _ := openSetup(t, h)
	signedIn := make([]bool, requests)
	var wg sync.WaitGroup
	for i := range requests {
		wg.Go(func() {
			signedIn[i] = signsIn(submitSetup(h, fmt.Sprintf("admin%d", i), code))
		})
	}
	wg.Wait()

	wantAdmins(t, st, 1)
	n := 0
	for _, in := range signedIn {
		if in {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d callers signed in, want 1", n)
	}
}
