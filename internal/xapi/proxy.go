package xapi

import (
	"errors"
	"net/url"
)

// proxySchemes are the proxy URL schemes the TLS client dials.
var proxySchemes = map[string]bool{
	"http": true, "https": true, "socks4": true, "socks4a": true, "socks5": true, "socks5h": true,
}

// errProxyUnreadable is the error for a proxy value that is not a URL.
var errProxyUnreadable = errors.New("the proxy is not a URL; use scheme://[user:password@]host:port")

// ProxyDisplay is a stored proxy URL without its user name and password, for
// the panel to show which proxy an account uses.
func ProxyDisplay(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "unreadable proxy"
	}
	return u.Scheme + "://" + u.Host
}

// ValidateProxy checks a proxy URL before it is stored, because the client
// builder refuses a value it cannot dial: a bad Settings proxy stopped the
// server at its next start, and the panel to fix it went down with it. An empty
// value means no proxy. The error never repeats the value, since a proxy URL
// can carry a password.
func ValidateProxy(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return errProxyUnreadable
	}
	if !proxySchemes[u.Scheme] {
		// The scheme is not quoted: without "://", url.Parse reads a user name as
		// the scheme ("alice:secret@host" has scheme "alice").
		return errors.New("the proxy scheme is not supported; use http, https, socks4, socks4a, socks5 or socks5h")
	}
	if u.Hostname() == "" {
		return errors.New("the proxy has no host; use scheme://[user:password@]host:port")
	}
	return nil
}
