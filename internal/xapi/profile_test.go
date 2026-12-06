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

// TestSessionUAFollowsProfile checks a session with no User-Agent setting sends
// the Chrome version of the profile it actually handshakes with, including a
// profile chosen in Settings and a mistyped one (which resolves to the default),
// while an explicit User-Agent setting is kept as given.
func TestSessionUAFollowsProfile(t *testing.T) {
	cases := []struct{ ua, profile, wantProfile, wantUA string }{
		{"", "chrome_146", "chrome_146", "Chrome/146."},
		{"", "chrome_146_PSK", "chrome_146_PSK", "Chrome/146."},
		{"", "", defaultProfile, "Chrome/154."},
		{"", "no_such_profile", defaultProfile, "Chrome/154."},
		{"Custom/1.0", "chrome_146", "chrome_146", "Custom/1.0"},
	}
	for _, tc := range cases {
		if got := resolveProfile(tc.profile); got != tc.wantProfile {
			t.Errorf("resolveProfile(%q) = %q, want %q", tc.profile, got, tc.wantProfile)
		}
		sess, err := NewSession(tc.ua, "", "", tc.profile)
		if err != nil {
			t.Fatalf("NewSession(%q, %q): %v", tc.ua, tc.profile, err)
		}
		if !strings.Contains(sess.userAgent, tc.wantUA) {
			t.Errorf("NewSession(%q, %q) user agent %q lacks %q", tc.ua, tc.profile, sess.userAgent, tc.wantUA)
		}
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
