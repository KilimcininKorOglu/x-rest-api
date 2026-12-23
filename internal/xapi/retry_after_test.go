package xapi

import (
	"errors"
	"io"
	"math"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
)

// refusal is an x.com that answers every request with one status and one set
// of headers.
type refusal struct {
	tls_client.HttpClient
	status int
	header map[string]string
}

func (r *refusal) Do(*http.Request) (*http.Response, error) {
	h := http.Header{}
	for k, v := range r.header {
		h.Set(k, v)
	}
	return &http.Response{StatusCode: r.status, Header: h, Body: io.NopCloser(strings.NewReader("Rate limit exceeded\n"))}, nil
}

// refusedCalls are the ways a request goes out: GraphQL, REST and media upload
// with an account, and oEmbed without one.
var refusedCalls = map[string]func(*XClient) error{
	"oembed": func(c *XClient) error {
		_, err := c.sess.TweetOEmbed("12", OEmbedOptions{})
		return err
	},
	"graphql": func(c *XClient) error {
		_, err := c.call("UserTweets", map[string]any{"userId": "12"})
		return err
	},
	"rest": func(c *XClient) error {
		_, err := c.callForm("Follow", "https://x.com/i/api/1.1/friendships/create.json", url.Values{"user_id": {"12"}})
		return err
	},
	"upload": func(c *XClient) error {
		req, err := http.NewRequest(http.MethodPost, "https://upload.x.com/i/media/upload.json", nil)
		if err != nil {
			return err
		}
		_, err = c.doUpload("MediaUpload", req)
		return err
	},
}

// TestRateLimitErrorTellsTheWait checks a 429 carries how long x.com asks to
// wait: the seconds of Retry-After (RFC 9110 delay-seconds) when it sends them,
// else the time to x-rate-limit-reset. A value that names no future time, and
// any other status, gives no wait, and a wait is never longer than a day.
func TestRateLimitErrorTellsTheWait(t *testing.T) {
	in := func(d time.Duration) string { return strconv.FormatInt(time.Now().Add(d).Unix(), 10) }
	cases := []struct {
		name   string
		status int
		header map[string]string
		want   time.Duration
	}{
		{"reset", 429, map[string]string{"x-rate-limit-reset": in(10 * time.Minute)}, 10 * time.Minute},
		{"retry-after first", 429, map[string]string{"Retry-After": "30", "x-rate-limit-reset": in(10 * time.Minute)}, 30 * time.Second},
		{"unreadable retry-after", 429, map[string]string{"Retry-After": "soon", "x-rate-limit-reset": in(10 * time.Minute)}, 10 * time.Minute},
		{"past reset", 429, map[string]string{"x-rate-limit-reset": in(-time.Minute)}, 0},
		{"negative", 429, map[string]string{"Retry-After": "-5"}, 0},
		{"no headers", 429, nil, 0},
		{"absurd retry-after", 429, map[string]string{"Retry-After": strconv.Itoa(math.MaxInt)}, 24 * time.Hour},
		{"absurd reset", 429, map[string]string{"x-rate-limit-reset": strconv.Itoa(math.MaxInt64)}, 24 * time.Hour},
		{"other status", 403, map[string]string{"x-rate-limit-reset": in(10 * time.Minute)}, 0},
	}
	for _, tc := range cases {
		for via, call := range refusedCalls {
			t.Run(tc.name+"/"+via, func(t *testing.T) {
				c := NewClientFor(&Session{client: &refusal{status: tc.status, header: tc.header}, txID: "pinned"}, Account{AuthToken: "a", CT0: "b"})
				up, ok := errors.AsType[*UpstreamError](call(c))
				if !ok || up.Status != tc.status {
					t.Fatalf("error %v; want an UpstreamError with status %d", up, tc.status)
				}
				if up.RetryAfter > tc.want || up.RetryAfter < tc.want-5*time.Second {
					t.Errorf("RetryAfter = %v, want %v", up.RetryAfter, tc.want)
				}
			})
		}
	}
}
