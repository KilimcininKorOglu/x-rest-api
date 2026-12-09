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

// TestDefaultProfileResumesSessions checks the default profile is the _PSK
// variant: real Chrome resumes TLS sessions, and only the _PSK profile's resumed
// handshake matched Chrome 158 on a TLS echo; the plain profile never resumes.
func TestDefaultProfileResumesSessions(t *testing.T) {
	if defaultProfile != "chrome_154_PSK" {
		t.Errorf("defaultProfile = %q, want chrome_154_PSK", defaultProfile)
	}
}

// TestSessionUAFollowsProfile checks a session with no User-Agent setting sends
// the Chrome version that handshakes like its profile: Chrome 158 for the
// chrome_154 profiles (measured the same handshake), the profile's own version
// for an older profile chosen in Settings, and the default for a mistyped one,
// while an explicit User-Agent setting is kept as given.
func TestSessionUAFollowsProfile(t *testing.T) {
	cases := []struct{ ua, profile, wantProfile, wantUA string }{
		{"", "chrome_146", "chrome_146", "Chrome/146."},
		{"", "chrome_146_PSK", "chrome_146_PSK", "Chrome/146."},
		{"", "chrome_154", "chrome_154", "Chrome/158."},
		{"", "chrome_154_PSK", "chrome_154_PSK", "Chrome/158."},
		{"", "", defaultProfile, "Chrome/158."},
		{"", "no_such_profile", defaultProfile, "Chrome/158."},
		{"", "firefox_117", defaultProfile, "Chrome/158."},
		{"", "safari_16_0", defaultProfile, "Chrome/158."},
		{"", "brave_146", defaultProfile, "Chrome/158."},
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

// TestValidateProfileAcceptsOnlyChrome checks the client_profile setting takes
// only empty or a chrome_ profile the library knows. The User-Agent and the
// client hints always name Chrome, so a Firefox, Safari or Brave handshake under
// them, or a name the library does not know, is refused.
func TestValidateProfileAcceptsOnlyChrome(t *testing.T) {
	for _, ok := range []string{"", "chrome_146", "chrome_154_PSK", "chrome_116_PSK_PQ"} {
		if err := ValidateProfile(ok); err != nil {
			t.Errorf("ValidateProfile(%q) = %v, want nil", ok, err)
		}
	}
	for _, bad := range []string{"firefox_117", "safari_16_0", "brave_146", "chrome_999", "no_such_profile", "chrome_"} {
		if err := ValidateProfile(bad); err == nil {
			t.Errorf("ValidateProfile(%q) = nil, want an error", bad)
		}
	}
}

// TestDefaultUAMatchesProfile checks the default User-Agent names the Chrome
// that handshakes like the default profile: a browser never sends one Chrome's
// header over another Chrome's handshake, and the mismatch marks the client as
// automated.
func TestDefaultUAMatchesProfile(t *testing.T) {
	if got := profileUA(defaultProfile); got != defaultUA {
		t.Errorf("profileUA(%s) = %q, want defaultUA %q", defaultProfile, got, defaultUA)
	}
	if !strings.Contains(defaultUA, "Chrome/158.0.0.0") {
		t.Errorf("defaultUA %q does not name Chrome 158", defaultUA)
	}
}
