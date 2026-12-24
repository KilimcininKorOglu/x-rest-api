package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"x-rest-api/internal/logging"
	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// cooldown durations applied when an account trips an upstream wall on one op.
const (
	cooldownRateLimit = 15 * time.Minute // 429
	cooldownNotFound  = 5 * time.Minute  // 404 under load
	cooldownTransport = 5 * time.Minute  // x.com not reached through the account (a dead proxy)
)

// Pool hands out enabled accounts round-robin for read ops, skipping any account
// that is locked (cooling down) for the requested op. x.com rate-limits each op
// separately, so locks are per-op, not per-account.
type Pool struct {
	st  *store.Store
	mu  sync.Mutex
	idx int
}

// NewPool builds a rotation pool backed by the store.
func NewPool(st *store.Store) *Pool { return &Pool{st: st} }

// noAccountError reports that no account can serve all of ops now. wait is how
// long until the first one can; 0 when none comes free by itself.
type noAccountError struct {
	ops  []string
	wait time.Duration
}

func (e *noAccountError) Error() string {
	return fmt.Sprintf("no available accounts for %s (all disabled, cooling down, or over the daily cap)", strings.Join(e.ops, " and "))
}

// errDailyLimit signals a read that names an account at its daily cap -> 429.
var errDailyLimit = errors.New("the account is at its daily request cap")

// dayEnd is the end of the UTC day of now, when the daily counts start again.
func dayEnd(now time.Time) time.Time {
	return now.UTC().Truncate(24 * time.Hour).Add(24 * time.Hour)
}

// Wait is how long until an enabled account can serve all of ops: until the
// first account is past its locks on them and its daily cap. It is 0 when an
// account is free now and when no account is enabled.
func (p *Pool) Wait(ops ...string) (time.Duration, error) {
	accts, err := p.st.ListAccounts()
	if err != nil {
		return 0, err
	}
	locks, err := p.st.ActiveLocksByAccount()
	if err != nil {
		return 0, err
	}
	limit, err := p.st.SettingInt(store.SettingDailyRequestLimit)
	if err != nil {
		return 0, err
	}
	now := time.Now()
	first := now
	found := false
	for _, a := range accts {
		if !a.Enabled {
			continue
		}
		if free := freeAt(a, locks[a.ID], ops, limit, now); !found || free.Before(first) {
			first, found = free, true
		}
	}
	return first.Sub(now), nil
}

// freeAt is when the account can serve all of ops again: now, or the latest end
// of its locks on them and of the UTC day whose request cap it used up.
func freeAt(a store.Account, locks []store.AccountLock, ops []string, limit int, now time.Time) time.Time {
	free := now
	if store.OverDailyCap(a, limit, now) {
		free = dayEnd(now)
	}
	for _, l := range locks {
		if slices.Contains(ops, l.Op) && l.UnlockUntil.After(free) {
			free = l.UnlockUntil
		}
	}
	return free
}

// Next returns the next account available for all of ops, round-robin, and counts
// a read on it, or a noAccountError when there is none. A daily cap that cannot
// be read is an error: treating it as 0 would lift the cap. The context of the
// pool's methods only names the request in the log; it never ends their work.
func (p *Pool) Next(ctx context.Context, ops ...string) (store.Account, error) {
	limit, err := p.st.SettingInt(store.SettingDailyRequestLimit)
	if err != nil {
		return store.Account{}, err
	}
	avail, err := p.st.ListAvailableAccountsForOps(ops...)
	if err != nil {
		return store.Account{}, err
	}
	now := time.Now()
	avail = slices.DeleteFunc(avail, func(a store.Account) bool { return store.OverDailyCap(a, limit, now) })
	start := p.turn()
	for i := range avail {
		a := avail[(start+i)%len(avail)]
		ok, err := p.count(ctx, a.ID, limit)
		if err != nil {
			return store.Account{}, err
		}
		if ok {
			return a, nil
		}
	}
	wait, err := p.Wait(ops...)
	if err != nil {
		return store.Account{}, err
	}
	return store.Account{}, &noAccountError{ops: ops, wait: wait}
}

// turn returns the round-robin position of the next read.
func (p *Pool) turn() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.idx++
	return p.idx - 1
}

// Use counts a read on an account the request names, or returns errDailyLimit
// when the account is at its daily cap.
func (p *Pool) Use(ctx context.Context, id int64) error {
	limit, err := p.st.SettingInt(store.SettingDailyRequestLimit)
	if err != nil {
		return err
	}
	ok, err := p.count(ctx, id, limit)
	if err == nil && !ok {
		err = errDailyLimit
	}
	return err
}

// count counts a read before it is sent, so requests that run at the same time
// and reads that fail count too. It returns false for an account at its cap.
// Without a cap nothing depends on the count, so a failed write is only logged.
func (p *Pool) count(ctx context.Context, id int64, limit int) (bool, error) {
	ok, err := p.st.UseAccount(id, limit)
	if err != nil && limit <= 0 {
		logging.Errorf(ctx, "pool: count a read on account %d: %v", id, err)
		return true, nil
	}
	return ok, err
}

// Fail locks an account for one op when it hits a rate-limit-style wall, so
// rotation skips it for that op until it recovers (other ops stay usable).
func (p *Pool) Fail(ctx context.Context, id int64, op string, status int) {
	var d time.Duration
	switch status {
	case 429:
		d = cooldownRateLimit
	case 404:
		d = cooldownNotFound
	default:
		return
	}
	p.lock(ctx, id, op, time.Now().Add(d))
}

// FailTransport locks an account for one op when x.com could not be reached
// through it, so rotation tries the op on other accounts while its proxy or
// network is down.
func (p *Pool) FailTransport(ctx context.Context, id int64, op string) {
	p.lock(ctx, id, op, time.Now().Add(cooldownTransport))
}

// Observe applies the upstream rate-limit headers: when an account's remaining
// budget for op falls to the reserve, lock it until the exact reset time so
// rotation skips it while the rest stays for the account owner.
func (p *Pool) Observe(ctx context.Context, id int64, op string, rl *xapi.RateLimit) {
	if rl == nil || rl.Reset == 0 || rl.Remaining > p.reserveFloor(ctx, rl.Limit) {
		return
	}
	reset := time.Unix(rl.Reset, 0)
	if reset.After(time.Now()) {
		p.lock(ctx, id, op, reset)
	}
}

// reserveFloor is the remaining count at which an op with this limit is locked:
// the reserve percent of the limit, rounded up. An unknown limit (0) gives 0. A
// reserve setting that cannot be read is logged and treated as 0, the lock at
// exhaustion; the upstream call has already run, so the read is not failed.
func (p *Pool) reserveFloor(ctx context.Context, limit int) int {
	pct, err := p.st.RateLimitReserve()
	if err != nil {
		logging.Errorf(ctx, "pool: rate-limit reserve: %v", err)
		return 0
	}
	return (limit*pct + 99) / 100
}

// lock records a per-op cooldown. The upstream call has already run when this is
// called, so a failed write must not fail the response (a client retry could
// repeat a write); it is logged so a broken store cannot hide behind rotation.
func (p *Pool) lock(ctx context.Context, id int64, op string, until time.Time) {
	if err := p.st.LockAccountOp(id, op, until); err != nil {
		logging.Errorf(ctx, "pool: lock account %d for %s: %v", id, op, err)
	}
}

// toXAPI converts a stored account into the transport account.
func toXAPI(a store.Account) xapi.Account {
	return xapi.Account{ID: a.ID, Label: a.Label, AuthToken: a.AuthToken, CT0: a.CT0, Proxy: a.Proxy}
}
