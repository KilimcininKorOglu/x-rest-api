package server

import (
	"testing"

	"x-rest-api/internal/store"
)

// TestToXAPICarriesProxy checks the account a request runs on keeps its own
// proxy on the way to the x.com client; without it the account would leave
// through the Settings proxy.
func TestToXAPICarriesProxy(t *testing.T) {
	const proxy = "socks5://proxy.example.com:1080"
	if got := toXAPI(store.Account{ID: 1, Label: "alice", AuthToken: "at", CT0: "ct", Proxy: proxy}).Proxy; got != proxy {
		t.Errorf("proxy = %q, want %q", got, proxy)
	}
}
