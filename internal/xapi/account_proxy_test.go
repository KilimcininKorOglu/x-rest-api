package xapi

import (
	"bufio"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"

	tls_client "github.com/bogdanfinn/tls-client"
)

// connectRecorder is a local HTTP proxy that records the target of every
// CONNECT it receives and then closes the connection, so a request through it
// reaches no one.
type connectRecorder struct {
	ln      net.Listener
	mu      sync.Mutex
	targets []string
}

func newConnectRecorder(t *testing.T) *connectRecorder {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	p := &connectRecorder{ln: ln}
	t.Cleanup(func() {
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Errorf("close listener: %v", err)
		}
	})
	go p.serve()
	return p
}

func (p *connectRecorder) serve() {
	for {
		conn, err := p.ln.Accept()
		if err != nil {
			return
		}
		line, err := bufio.NewReader(conn).ReadString('\n')
		if err == nil {
			p.mu.Lock()
			p.targets = append(p.targets, strings.TrimSpace(line))
			p.mu.Unlock()
		}
		if err := conn.Close(); err != nil {
			return
		}
	}
}

// url is the proxy URL of the recorder.
func (p *connectRecorder) url() string { return "http://" + p.ln.Addr().String() }

// seen returns the request lines the recorder received.
func (p *connectRecorder) seen() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.targets...)
}

// sawX reports whether the recorder received a CONNECT to x.com.
func (p *connectRecorder) sawX() bool {
	for _, line := range p.seen() {
		if strings.HasPrefix(line, "CONNECT x.com:443 ") {
			return true
		}
	}
	return false
}

func proxiedSession(t *testing.T, settingsProxy string) *Session {
	t.Helper()
	s, err := NewSession("", settingsProxy, "pinned", "")
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	return s
}

// TestAccountRequestsLeaveThroughItsProxy checks an account with its own proxy
// sends through that proxy and never through the Settings proxy, and an
// account without one sends through the Settings proxy.
func TestAccountRequestsLeaveThroughItsProxy(t *testing.T) {
	settings, own := newConnectRecorder(t), newConnectRecorder(t)
	s := proxiedSession(t, settings.url())

	if _, err := NewClientFor(s, Account{ID: 1, Label: "alice", AuthToken: "a", CT0: "b", Proxy: own.url()}).Me(); err == nil {
		t.Fatal("Me through a closing proxy succeeded")
	}
	if !own.sawX() || len(settings.seen()) != 0 {
		t.Fatalf("alice: own proxy saw %v, Settings proxy saw %v; want x.com only on her own", own.seen(), settings.seen())
	}
	if _, err := NewClientFor(s, Account{ID: 2, Label: "bob", AuthToken: "c", CT0: "d"}).Me(); err == nil {
		t.Fatal("Me through a closing proxy succeeded")
	}
	if !settings.sawX() {
		t.Errorf("bob: Settings proxy saw %v, want x.com", settings.seen())
	}
}

// TestNewProxyAppliesOnNextRequest checks a changed proxy takes effect on the
// account's next request, with no restart: the kept client is rebuilt.
func TestNewProxyAppliesOnNextRequest(t *testing.T) {
	first, second := newConnectRecorder(t), newConnectRecorder(t)
	s := proxiedSession(t, "")
	acct := Account{ID: 1, Label: "alice", AuthToken: "a", CT0: "b", Proxy: first.url()}
	if _, err := NewClientFor(s, acct).Me(); err == nil {
		t.Fatal("Me through a closing proxy succeeded")
	}
	acct.Proxy = second.url()
	if _, err := NewClientFor(s, acct).Me(); err == nil {
		t.Fatal("Me through a closing proxy succeeded")
	}
	if n := len(first.seen()); n != 1 || !second.sawX() {
		t.Errorf("first proxy saw %d requests, second saw %v; want 1 and x.com", n, second.seen())
	}
}

// TestHomePageLoadsThroughAccountProxy checks the cookie-less x.com/i/jf/ load
// goes through the Settings proxy, and the x.com/home load that follows its
// failure, made with the page account's cookies, goes through that account's
// proxy, not the Settings proxy.
func TestHomePageLoadsThroughAccountProxy(t *testing.T) {
	settings, own := newConnectRecorder(t), newConnectRecorder(t)
	s := proxiedSession(t, settings.url())
	s.SetHomeAccount(func() (Account, error) {
		return Account{ID: 1, Label: "alice", AuthToken: "a", CT0: "b", Proxy: own.url()}, nil
	})
	if _, err := s.fetchHome(t.Context()); err == nil {
		t.Fatal("fetchHome through a closing proxy succeeded")
	}
	if n := len(settings.seen()); n != 1 || !settings.sawX() {
		t.Errorf("Settings proxy saw %v; want one x.com request, the jf load", settings.seen())
	}
	if n := len(own.seen()); n != 1 || !own.sawX() {
		t.Errorf("own proxy saw %v; want one x.com request, the home load", own.seen())
	}
}

// TestDeadProxyErrorHidesPassword checks the real client's error for a proxy
// it cannot reach does not repeat the password: the panel shows and logs it.
func TestDeadProxyErrorHidesPassword(t *testing.T) {
	s, err := NewSession("", "", "pinned", "")
	if err != nil {
		t.Fatalf("new session: %v", err)
	}
	for _, scheme := range []string{"http", "https", "socks4", "socks5", "socks5h"} {
		proxy := scheme + "://alice:secret@127.0.0.1:1"
		_, err := NewClientFor(s, Account{AuthToken: "cookie-a", CT0: "cookie-b", Proxy: proxy}).Me()
		if err == nil || !strings.Contains(err.Error(), "127.0.0.1:1: connect:") {
			t.Fatalf("%s: Me err = %v, want the failed connection to the proxy", scheme, err)
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "cookie-") {
			t.Errorf("%s: Me err = %v, want no password and no cookie in it", scheme, err)
		}
	}
}

// TestBuildErrorHidesProxyPassword checks a client that cannot be built fails
// with an error that does not repeat the proxy password: the TLS client puts
// the whole URL into its parse errors, and the error reaches the caller.
func TestBuildErrorHidesProxyPassword(t *testing.T) {
	const proxy = "http://alice:secret@127.0.0.1:1"
	s := &Session{client: &countFake{}, txID: "pinned", build: func(p string, _ bool) (tls_client.HttpClient, error) {
		return nil, errors.New(`parse "` + p + `": bad`)
	}}
	_, err := NewClientFor(s, Account{ID: 1, Label: "alice", AuthToken: "a", CT0: "b", Proxy: proxy}).Me()
	if err == nil || strings.Contains(err.Error(), "secret") {
		t.Errorf("Me err = %v, want an error without the password", err)
	}
}
