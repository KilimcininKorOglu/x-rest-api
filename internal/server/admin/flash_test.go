package admin

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

// maxCookie is the size of name and value together that every browser stores
// (RFC 6265, section 6.1).
const maxCookie = 4096

// passFlash sends a message through the cookie of one reply into the next
// request, and returns the cookie and what the next page shows.
func passFlash(t *testing.T, msg string) (*http.Cookie, map[string]string) {
	t.Helper()
	rec := httptest.NewRecorder()
	setFlash(rec, httptest.NewRequest(http.MethodPost, "/", nil), "err", msg)
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("setFlash set %d cookies, want 1", len(cookies))
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookies[0])
	return cookies[0], readFlash(httptest.NewRecorder(), req)
}

// TestFlashKeepsEveryCharacter checks a message arrives as it was written. A
// cookie value may not hold quotes, semicolons, backslashes, line breaks or
// non-ASCII text (RFC 6265), and net/http drops them with a log line.
func TestFlashKeepsEveryCharacter(t *testing.T) {
	for _, msg := range []string{
		`log_retention_days must be a whole number of 0 or more, got "abc"`,
		`{"errors":[{"message":"a; b\c","code":32}]}`,
		"çok uzun, 日本語\nsecond line | with a bar", "",
	} {
		logged := captureLog(t)
		_, flash := passFlash(t, msg)
		if flash["Type"] != "err" || flash["Msg"] != msg {
			t.Errorf("flash %q arrived as %q", msg, flash)
		}
		if logged.Len() != 0 {
			t.Errorf("flash %q logged %q", msg, logged)
		}
	}
}

// TestLongFlashFitsACookie checks a long message is cut to a size a browser
// stores, between two characters.
func TestLongFlashFitsACookie(t *testing.T) {
	for _, char := range []string{"a", "ç", "語"} {
		msg := "x" + strings.Repeat(char, 100_000)
		c, flash := passFlash(t, msg)
		if size := len(c.Name) + len(c.Value); size > maxCookie {
			t.Errorf("%s: cookie of %d bytes, want at most %d", char, size, maxCookie)
		}
		start := strings.TrimSuffix(flash["Msg"], "…")
		if len(start) < 1000 || !strings.HasPrefix(msg, start) || !utf8.ValidString(flash["Msg"]) {
			t.Errorf("%s: message of %d bytes is not the start of the original", char, len(start))
		}
	}
}

// TestForeignFlashCookieIsIgnored checks a cookie the panel did not write shows
// nothing and breaks no page.
func TestForeignFlashCookieIsIgnored(t *testing.T) {
	for _, value := range []string{"err|plain text of an older version", "err|a", "no bar", "|", "bad|" + base64.RawURLEncoding.EncodeToString([]byte("planted"))} {
		h := New(seededStore(t), nil, nil, nil)
		cookies := sessionCookie + "=" + sessionA + "; flash=" + value
		rec := get(h, "/feeds", &http.Cookie{Name: sessionCookie, Value: sessionA}, map[string]string{"Cookie": cookies})
		shown := strings.Contains(rec.Body.String(), `class="flash`)
		if rec.Code != http.StatusOK || shown {
			t.Errorf("cookie %q: status %d, flash shown %v; want 200 and no flash", value, rec.Code, shown)
		}
	}
}
