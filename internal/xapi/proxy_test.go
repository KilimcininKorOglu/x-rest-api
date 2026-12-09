package xapi

import (
	"strings"
	"testing"
)

// TestValidateProxyAcceptsWhatTheClientDials checks every value the check lets
// through also builds a session, because a stored value the client builder
// refuses stops the server at its next start.
func TestValidateProxyAcceptsWhatTheClientDials(t *testing.T) {
	for _, p := range []string{
		"",
		"http://127.0.0.1:8080",
		"https://proxy.example.com:443",
		"socks5://127.0.0.1:1080",
		"socks5h://user:secret@proxy.example.com:1080",
		"socks4://127.0.0.1:1080",
		"socks4a://127.0.0.1:1080",
	} {
		if err := ValidateProxy(p); err != nil {
			t.Errorf("ValidateProxy(%q) = %v, want nil", p, err)
			continue
		}
		if _, err := NewSession("", p, "", ""); err != nil {
			t.Errorf("NewSession with accepted proxy %q: %v", p, err)
		}
	}
}

// TestValidateProxyRefusesWhatStopsTheStart checks the values measured to stop
// NewSession (no scheme, a bare host:port, an unsupported scheme, a bad escape)
// and a URL without a host are refused, and that no error repeats the user
// name or password a proxy URL can carry.
func TestValidateProxyRefusesWhatStopsTheStart(t *testing.T) {
	for _, p := range []string{
		"bad",
		"127.0.0.1:8080",
		"ftp://alice:secret@127.0.0.1:21",
		"http://alice:secret@%zz",
		"http://",
		"socks5:alice:secret",
		"alice:secret@proxy.example.com:8080",
	} {
		err := ValidateProxy(p)
		if err == nil {
			t.Errorf("ValidateProxy(%q) = nil, want an error", p)
			continue
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "alice") {
			t.Errorf("ValidateProxy(%q) error %q repeats the credentials", p, err)
		}
	}
}
