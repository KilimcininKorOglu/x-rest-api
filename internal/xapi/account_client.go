package xapi

import (
	"errors"
	"fmt"
	"strings"

	http "github.com/bogdanfinn/fhttp"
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
// together. The client goes through the account's proxy, or the Settings proxy
// when the account has none. It is kept per account id and rebuilt when the
// account's auth_token or proxy changes, so a new proxy applies on the next
// request. An account without an id (a cookie check before the insert) gets a
// client that is not kept. A session built for tests has no builder and sends
// every account through its single client. There is no fallback: a client that
// cannot be built is an error, never the shared one, which would leave from
// another address.
func (s *Session) accountClient(a Account) (tls_client.HttpClient, error) {
	if s.build == nil {
		return s.client, nil
	}
	proxy := s.proxyFor(a)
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

// ForgetAccount drops the kept transport of a deleted account: its cookies,
// proxy and idle connections. A request still running keeps the client it has.
func (s *Session) ForgetAccount(id int64) {
	s.acctMu.Lock()
	defer s.acctMu.Unlock()
	if old, kept := s.accts[id]; kept {
		old.client.CloseIdleConnections()
		delete(s.accts, id)
	}
}

// proxyFor is the proxy an account's requests go through.
func (s *Session) proxyFor(a Account) string {
	if a.Proxy != "" {
		return a.Proxy
	}
	return s.proxy
}

// newAccountClient builds one account's client with a cookie jar.
func (s *Session) newAccountClient(a Account, proxy string) (tls_client.HttpClient, error) {
	cl, err := s.build(proxy, true)
	if err != nil {
		return nil, fmt.Errorf("build client for account %q: %w", a.Label, redactProxy(err, proxy))
	}
	return cl, nil
}

// redactProxy removes the proxy URL from a client builder error, because the
// TLS client repeats the URL, password included, in it.
func redactProxy(err error, proxy string) error {
	if proxy == "" || !strings.Contains(err.Error(), proxy) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), proxy, "<proxy>"))
}

// pageDo returns the sender for a page GET made with an account's cookies (the
// x.com home page): the jar-less page client when the account uses the
// Settings proxy, else a jar-less client through the account's proxy, which
// release closes. A cookie-less GET (an asset) passes the zero Account.
func (s *Session) pageDo(a Account) (do func(*http.Request) (*http.Response, error), release func(), err error) {
	proxy := s.proxyFor(a)
	if s.build == nil || proxy == s.proxy {
		return s.do, func() {}, nil
	}
	cl, err := s.build(proxy, false)
	if err != nil {
		return nil, nil, fmt.Errorf("build page client for account %q: %w", a.Label, redactProxy(err, proxy))
	}
	return cl.Do, cl.CloseIdleConnections, nil
}
