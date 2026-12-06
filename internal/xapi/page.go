package xapi

import (
	"errors"
	"fmt"
	"io"

	http "github.com/bogdanfinn/fhttp"
)

// homeURL is the page that carries the web client's bundle URLs and the
// x-client-transaction-id inputs (verification key, ondemand chunk, animation
// frames).
const homeURL = "https://x.com/home"

// fetchHome loads the x.com home page.
func (s *Session) fetchHome() (string, error) {
	return s.getPage(homeURL, "")
}

// fetchAsset loads a static client asset (a bundle or a chunk on abs.twimg.com).
func (s *Session) fetchAsset(url string) (string, error) {
	return s.getPage(url, "")
}

// getPage performs a browser-like GET and returns the body. A non-2xx status is an
// error, so a block or error page is never parsed as the web client.
func (s *Session) getPage(url, cookie string) (string, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header = pageHeaders(s.userAgent, cookie)
	resp, err := s.do(req)
	if err != nil {
		return "", fmt.Errorf("GET %s: %w", url, err)
	}
	body, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		return "", fmt.Errorf("GET %s: read body: %w", url, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return "", fmt.Errorf("GET %s: http %d", url, resp.StatusCode)
	}
	return string(body), nil
}

// pageHeaders builds browser navigation headers in a fixed order. A non-empty
// cookie adds the Cookie header.
func pageHeaders(userAgent, cookie string) http.Header {
	h := http.Header{
		"accept":            {"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
		"accept-language":   {"en-US,en;q=0.9"},
		"user-agent":        {userAgent},
		http.HeaderOrderKey: {"accept", "accept-language", "user-agent"},
	}
	if cookie != "" {
		h["cookie"] = []string{cookie}
		h[http.HeaderOrderKey] = append(h[http.HeaderOrderKey], "cookie")
	}
	return h
}
