package xapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	http "github.com/bogdanfinn/fhttp"

	"x-rest-api/internal/logging"
)

// jfURL is a page that x.com serves the logged-in web client on to a request
// with no cookie. Measured: its bundle and chunk URLs match x.com/home loaded
// with an account's cookies, and x.com accepts the transaction-id built from it.
const jfURL = "https://x.com/i/jf/"

// homeURL is the page that carries the web client's bundle URLs and the
// x-client-transaction-id inputs (verification key, ondemand chunk, animation
// frames) when it is loaded with an account's cookies.
const homeURL = "https://x.com/home"

// webClientMarker appears in a page only when x.com serves the logged-in web
// client, whose bundles and ondemand chunk the parsers read.
const webClientMarker = "responsive-web/client-web"

// errNoHomeAccount marks an x.com/home load that sent no request, because no
// account was available to load the page as a logged-in browser.
var errNoHomeAccount = errors.New("no account to load x.com/home")

// fetchHome loads the page that carries the web client: x.com/i/jf/ with no
// cookie first, and x.com/home with the first enabled account's cookies when
// that fails. The jf request is always sent, so a failed load is never "no
// request sent" and its error does not wrap errNoHomeAccount.
func (s *Session) fetchHome(ctx context.Context) (string, error) {
	body, jfErr := s.fetchJF(ctx)
	if jfErr == nil {
		return body, nil
	}
	body, err := s.fetchAccountHome(ctx)
	if err != nil {
		return "", fmt.Errorf("load web client: %w; x.com/home: %v", jfErr, err)
	}
	logging.Warnf(ctx, "page: x.com/i/jf/ failed, loaded x.com/home with an account instead: %v", jfErr)
	return body, nil
}

// fetchJF loads x.com/i/jf/ with no cookie through the Settings proxy and
// fails when the page lacks the web client.
func (s *Session) fetchJF(ctx context.Context) (string, error) {
	body, err := s.getPage(ctx, jfURL, "")
	if err != nil {
		return "", err
	}
	if !strings.Contains(body, webClientMarker) {
		return "", errors.New("x.com/i/jf/ served a page without the web client")
	}
	return body, nil
}

// fetchAccountHome loads the x.com home page with an account's cookies. x.com
// serves a cookie-less request on this page a different client that carries
// neither the bundle URLs nor the ondemand chunk.
func (s *Session) fetchAccountHome(ctx context.Context) (string, error) {
	source := s.homeAccountSource()
	if source == nil {
		return "", errNoHomeAccount
	}
	acct, err := source()
	if err != nil {
		return "", fmt.Errorf("%w: %w", errNoHomeAccount, err)
	}
	// The page is loaded with the account's cookies, so it leaves through the
	// account's proxy like the account's API calls.
	do, release, err := s.pageDo(acct)
	if err != nil {
		return "", err
	}
	defer release()
	body, err := s.getPageVia(ctx, do, homeURL, s.cookie(acct))
	if err != nil {
		return "", err
	}
	if !strings.Contains(body, webClientMarker) {
		return "", fmt.Errorf("x.com/home served the logged-out page to account %q; its cookies are not accepted", acct.Label)
	}
	return body, nil
}

// fetchAsset loads a static client asset (a bundle or a chunk on abs.twimg.com).
func (s *Session) fetchAsset(ctx context.Context, url string) (string, error) {
	return s.get(ctx, s.do, url, assetHeaders(s.userAgent))
}

// getPage loads a page through the page client the way Chrome loads a page
// typed into the address bar, and returns the body.
func (s *Session) getPage(ctx context.Context, url, cookie string) (string, error) {
	return s.getPageVia(ctx, s.do, url, cookie)
}

// getPageVia loads a page through do the way Chrome loads a page typed into the
// address bar, and returns the body.
func (s *Session) getPageVia(ctx context.Context, do func(*http.Request) (*http.Response, error), url, cookie string) (string, error) {
	return s.get(ctx, do, url, s.navigationHeaders(cookie))
}

// get performs a GET with headers h through do and returns the body. A non-2xx
// status is an error, so a block or error page is never parsed as the web
// client.
func (s *Session) get(ctx context.Context, do func(*http.Request) (*http.Response, error), url string, h http.Header) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header = h
	resp, err := do(req)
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

// assetHeaders builds the headers of a client asset GET in a fixed order. An
// asset GET carries no cookie.
func assetHeaders(userAgent string) http.Header {
	return http.Header{
		"accept":            {"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"},
		"accept-language":   {acceptLanguage},
		"user-agent":        {userAgent},
		http.HeaderOrderKey: {"accept", "accept-language", "user-agent"},
	}
}
