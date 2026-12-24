package admin

import (
	"fmt"
	"maps"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"
)

// The wait starts with the fifth wrong password and doubles with every further
// one. A count is forgotten once no wait has run for forgetAfter.
const (
	freeFailures = 5
	firstWait    = 30 * time.Second
	longestWait  = 15 * time.Minute
	forgetAfter  = 15 * time.Minute
)

// throttle slows down guessing the admin password. It counts the attempts of
// each client address in memory, so a restart forgets them.
type throttle struct {
	mu      sync.Mutex
	clients map[netip.Prefix]attempts
}

// attempts are the password checks of one client since its last right password.
type attempts struct {
	n     int
	until time.Time // no further check before this
}

// refuse answers 429 when the client must wait. Else it counts the attempt and
// the caller checks the password. An attempt counts as wrong from the start,
// because attempts sent at the same time would otherwise all pass.
func (t *throttle) refuse(w http.ResponseWriter, r *http.Request) bool {
	wait := t.attempt(clientOf(r), time.Now())
	if wait <= 0 {
		return false
	}
	seconds := strconv.FormatInt(int64(math.Ceil(wait.Seconds())), 10)
	w.Header().Set("Retry-After", seconds)
	http.Error(w, fmt.Sprintf("too many wrong passwords from this address: try again in %s seconds", seconds), http.StatusTooManyRequests)
	return true
}

// attempt returns how long the client must still wait, or counts one attempt.
func (t *throttle) attempt(client netip.Prefix, now time.Time) time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	maps.DeleteFunc(t.clients, func(_ netip.Prefix, a attempts) bool { return now.Sub(a.until) >= forgetAfter })
	a := t.clients[client]
	if wait := a.until.Sub(now); wait > 0 {
		return wait
	}
	a.n++
	a.until = now
	if over := a.n - freeFailures; over >= 0 {
		// 30 s doubles past the longest wait in 5 steps; more would overflow.
		a.until = now.Add(min(firstWait<<min(over, 5), longestWait))
	}
	if t.clients == nil {
		t.clients = map[netip.Prefix]attempts{}
	}
	t.clients[client] = a
	return 0
}

// clear forgets the client's attempts after a right password.
func (t *throttle) clear(r *http.Request) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.clients, clientOf(r))
}

// clientOf returns the address the request came from: one IPv4 address or an
// IPv6 /64, which is what one IPv6 customer usually has. It reads no
// X-Forwarded-For, because any client can write one. An address that does not
// parse shares the zero prefix with the others of its kind.
func clientOf(r *http.Request) netip.Prefix {
	from, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Prefix{}
	}
	addr := from.Addr().Unmap()
	if addr.Is4() {
		return netip.PrefixFrom(addr, 32)
	}
	return netip.PrefixFrom(addr, 64).Masked()
}
