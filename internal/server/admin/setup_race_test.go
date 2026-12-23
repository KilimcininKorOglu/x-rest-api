package admin

import (
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"testing"
)

// TestConcurrentSetupCreatesOneAdmin checks setup requests that arrive together
// create one admin: a second one would be an account the operator does not
// know of, with full access to the panel.
func TestConcurrentSetupCreatesOneAdmin(t *testing.T) {
	const requests = 8
	st := openStore(t)
	h := New(st, nil, nil, nil)
	codes := make([]int, requests)
	var wg sync.WaitGroup
	for i := range requests {
		wg.Go(func() {
			form := url.Values{"username": {fmt.Sprintf("admin%d", i)}, "password": {"pw"}, "password2": {"pw"}, "csrf": {preToken}}
			codes[i] = post(h, "/setup", form, &http.Cookie{Name: csrfCookie, Value: preToken}).Code
		})
	}
	wg.Wait()

	n, err := st.CountAdmins()
	if err != nil {
		t.Fatalf("CountAdmins: %v", err)
	}
	if n != 1 {
		t.Errorf("admins = %d, want 1", n)
	}
	got := map[int]int{}
	for _, c := range codes {
		got[c]++
	}
	if got[http.StatusFound] != 1 || got[http.StatusForbidden] != requests-1 {
		t.Errorf("answers by status %v, want one 302 and the rest 403", got)
	}
}
