package xapi

import (
	"fmt"

	tls_client "github.com/bogdanfinn/tls-client"
)

// acctClient is the kept transport of one account and what it was built for.
type acctClient struct {
	token, proxy string
	client       tls_client.HttpClient
}

// accountClient returns the transport an account sends through: a client of its
// own with its own cookie jar. One jar shared by every account kept the cookies
// x.com sets for one account (guest_id, personalization_id, __cf_bm, measured)
// and sent them with every other account's requests, which ties the accounts
// together. The client is kept per account id and rebuilt when the account's
// auth_token changes. An account without an id (a cookie check before the
// insert) gets a client that is not kept. A session built for tests has no
// builder and sends every account through its single client. There is no
// fallback: a client that cannot be built is an error, never the shared one.
func (s *Session) accountClient(a Account) (tls_client.HttpClient, error) {
	if s.build == nil {
		return s.client, nil
	}
	proxy := s.proxy
	if a.ID == 0 {
		return s.newAccountClient(a, proxy)
	}
	s.acctMu.Lock()
	defer s.acctMu.Unlock()
	old, kept := s.accts[a.ID]
	if kept && old.token == a.AuthToken && old.proxy == proxy {
		return old.client, nil
	}
	cl, err := s.newAccountClient(a, proxy)
	if err != nil {
		return nil, err
	}
	if kept {
		old.client.CloseIdleConnections()
	}
	if s.accts == nil {
		s.accts = map[int64]acctClient{}
	}
	s.accts[a.ID] = acctClient{token: a.AuthToken, proxy: proxy, client: cl}
	return cl, nil
}

// newAccountClient builds one account's client with a cookie jar.
func (s *Session) newAccountClient(a Account, proxy string) (tls_client.HttpClient, error) {
	cl, err := s.build(proxy, true)
	if err != nil {
		return nil, fmt.Errorf("build client for account %q: %w", a.Label, err)
	}
	return cl, nil
}
