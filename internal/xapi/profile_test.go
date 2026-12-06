package xapi

import (
	"strings"
	"testing"

	"github.com/bogdanfinn/tls-client/profiles"
)

// TestDefaultProfileIsKnown checks the default TLS profile exists in the
// library. clientProfile silently falls back to the library default for an
// unknown name, so a profile the library dropped would ship a stale fingerprint
// without any error.
func TestDefaultProfileIsKnown(t *testing.T) {
	if _, ok := profiles.MappedTLSClients[defaultProfile]; !ok {
		t.Fatalf("defaultProfile %q is not in profiles.MappedTLSClients", defaultProfile)
	}
}

// TestDefaultUAMatchesProfile checks the User-Agent names the same Chrome major
// version as the TLS profile: a browser never sends a Chrome 146 header over a
// Chrome 154 handshake, and the mismatch marks the client as automated.
func TestDefaultUAMatchesProfile(t *testing.T) {
	major, ok := strings.CutPrefix(defaultProfile, "chrome_")
	if !ok {
		t.Fatalf("defaultProfile %q is not a chrome_ profile", defaultProfile)
	}
	if want := "Chrome/" + major + "."; !strings.Contains(defaultUA, want) {
		t.Errorf("defaultUA %q lacks %q for profile %s", defaultUA, want, defaultProfile)
	}
}
