package server

// On-demand account health check. Account validation is otherwise passive: a
// dead cookie only surfaces when a real read fails. This probe lets the operator
// ask the question directly, before a user request hits the bad account.

import (
	"context"
	"errors"
	"fmt"

	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// probeOp is the op the probe runs. Viewer is account-scoped, so a success
// proves the cookies identify a logged-in account rather than only that a public
// read works.
const probeOp = "Viewer"

// suspensionOp is the op name the probe's suspension read is observed under.
const suspensionOp = "VerifyCredentials"

// errNoHandle reports cookies that authenticate but name no handle. The label
// is the handle, so an account cannot be stored without one.
var errNoHandle = errors.New("the cookies authenticate but report no handle")

// errSuspended reports cookies that authenticate for an account x.com suspended.
var errSuspended = errors.New("x.com reports the account suspended")

// ProbeAccount checks whether one account's cookies still authenticate. It
// returns the handle the cookies identify, and whether the probe disabled the
// account. A real auth failure disables it through the same path a failed live
// read uses; a transient error or a rate limit leaves it enabled. Cookies that
// sign in still fail the test when verify_credentials reports the account
// suspended, and that also disables it.
func (s *Server) ProbeAccount(id int64) (string, bool, error) {
	acct, err := s.store.GetAccount(id)
	if err != nil {
		return "", false, fmt.Errorf("%w: read account: %w", store.ErrStorage, err)
	}
	cli := xapi.NewClientFor(s.sess, toXAPI(acct))
	u, err := cli.Me()
	if disabled, err := s.probeResult(acct.ID, probeOp, cli, err); err != nil {
		return "", disabled, err
	}
	suspended, err := cli.Suspended()
	if disabled, err := s.probeResult(acct.ID, suspensionOp, cli, err); err != nil {
		return "", disabled, err
	}
	if suspended {
		if err := s.store.DisableAccount(acct.ID, suspendedPrefix+"verify_credentials reports the account suspended"); err != nil {
			return "", false, fmt.Errorf("%w: disable suspended account: %w", store.ErrStorage, err)
		}
		return "", true, errSuspended
	}
	if u.ScreenName == "" {
		return "", false, errNoHandle
	}
	s.markAccountUsed(context.Background(), acct.ID)
	return u.ScreenName, false, nil
}

// probeResult records the rate limit of one probe call and turns its error into
// the probe's answer: a real auth failure or a suspension code disables the
// account through the same rule a failed live read uses.
func (s *Server) probeResult(id int64, op string, cli *xapi.XClient, err error) (bool, error) {
	s.observe(context.Background(), id, cli)
	if err == nil {
		return false, nil
	}
	s.metrics.upstreamError(op, err)
	if up := asUpstream(err); up != nil && isBanned(up) {
		s.disableBanned(context.Background(), id, up)
		return true, err
	}
	return false, err
}

// VerifyCookies resolves the handle a cookie pair belongs to, without touching
// the store. The account panel calls it before the insert, so a new account is
// labelled with the handle x.com reports rather than a name the operator typed.
// The check goes through the proxy the account is added with, so x.com never
// sees the cookies from another address.
func (s *Server) VerifyCookies(authToken, ct0, proxy string) (string, error) {
	cli := xapi.NewClientFor(s.sess, xapi.Account{AuthToken: authToken, CT0: ct0, Proxy: proxy})
	u, err := cli.Me()
	if err != nil {
		return "", err
	}
	if u.ScreenName == "" {
		return "", errNoHandle
	}
	return u.ScreenName, nil
}
