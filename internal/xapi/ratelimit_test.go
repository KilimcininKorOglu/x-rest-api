package xapi

import (
	"strings"
	"testing"

	http "github.com/bogdanfinn/fhttp"
)

// rlHeaders builds a response header set from name/value pairs.
func rlHeaders(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Set(kv[i], kv[i+1])
	}
	return h
}

// TestParseRateLimitReadsValidHeaders checks the three x-rate-limit-* headers
// are read as sent, without a log line.
func TestParseRateLimitReadsValidHeaders(t *testing.T) {
	buf := captureLog(t)
	rl := parseRateLimit(t.Context(), rlHeaders("x-rate-limit-limit", "150", "x-rate-limit-remaining", "0", "x-rate-limit-reset", "1796609783"))
	if rl == nil {
		t.Fatal("valid headers gave nil")
	}
	checkFields(t, []fieldCheck{
		{"Limit", rl.Limit, 150},
		{"Remaining", rl.Remaining, 0},
		{"Reset", rl.Reset, int64(1796609783)},
	})
	if buf.Len() != 0 {
		t.Errorf("log = %q, want nothing", buf.String())
	}
}

// TestParseRateLimitNeedsRemainingAndReset checks a response that lacks either
// remaining or reset yields no rate limit, so a missing value never reads as an
// exhausted budget, and logs nothing.
func TestParseRateLimitNeedsRemainingAndReset(t *testing.T) {
	buf := captureLog(t)
	cases := []http.Header{
		rlHeaders(),
		rlHeaders("x-rate-limit-reset", "1796609783"),
		rlHeaders("x-rate-limit-remaining", "0"),
		rlHeaders("x-rate-limit-limit", "150", "x-rate-limit-reset", "1796609783"),
	}
	for i, h := range cases {
		if rl := parseRateLimit(t.Context(), h); rl != nil {
			t.Errorf("case %d: got %+v, want nil", i, *rl)
		}
	}
	if buf.Len() != 0 {
		t.Errorf("log = %q, want nothing for absent headers", buf.String())
	}
}

// TestParseRateLimitIgnoresMalformedHeaders checks a remaining or reset that is
// not a non-negative number yields no rate limit, so the pool cannot lock the
// account on it, and is logged once with a bounded value.
func TestParseRateLimitIgnoresMalformedHeaders(t *testing.T) {
	bad := []string{"abc", "1.5", "-1", "99999999999999999999", strings.Repeat("9x", 2000), "0\nforged"}
	for _, name := range []string{"x-rate-limit-remaining", "x-rate-limit-reset"} {
		for _, v := range bad {
			buf := captureLog(t)
			h := rlHeaders("x-rate-limit-remaining", "0", "x-rate-limit-reset", "1796609783")
			h.Set(name, v)
			if rl := parseRateLimit(t.Context(), h); rl != nil {
				t.Errorf("%s %.20q: got %+v, want nil", name, v, *rl)
			}
			out := buf.String()
			if strings.Count(out, "\n") != 1 || !strings.Contains(out, name) || len(out) > 120 {
				t.Errorf("%s %.20q: log %q, want one bounded line naming the header", name, v, out)
			}
		}
	}
}

// TestParseRateLimitKeepsBudgetWithBadLimit checks an unreadable limit header is
// logged but does not discard the remaining and reset the pool decides on.
func TestParseRateLimitKeepsBudgetWithBadLimit(t *testing.T) {
	buf := captureLog(t)
	rl := parseRateLimit(t.Context(), rlHeaders("x-rate-limit-limit", "lots", "x-rate-limit-remaining", "3", "x-rate-limit-reset", "1796609783"))
	if rl == nil || rl.Remaining != 3 || rl.Reset != 1796609783 || rl.Limit != 0 {
		t.Errorf("got %+v, want remaining 3, reset kept, limit 0", rl)
	}
	if !strings.Contains(buf.String(), "x-rate-limit-limit") {
		t.Errorf("log = %q, want the unreadable limit named", buf.String())
	}
}
