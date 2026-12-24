package xapi

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	http "github.com/bogdanfinn/fhttp"
	tls_client "github.com/bogdanfinn/tls-client"
	"github.com/bogdanfinn/tls-client/profiles"

	"x-rest-api/internal/logging"
)

// bearer is the public web-client token hardcoded in x.com's main.js. It is not
// a secret: every browser and every client sends the same one. It identifies the
// app, not the user.
const bearer = "AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs=" +
	"1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA"

// defaultUA is profileUA(defaultProfile): the Chrome that handshakes like the
// default profile.
const defaultUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/158.0.0.0 Safari/537.36"

// defaultProfile is the TLS profile used when the client_profile setting is
// empty. The _PSK variant resumes TLS sessions as Chrome does: measured against
// a TLS echo, its resumed handshake equals Chrome 158's (JA4, peetprint and
// HTTP/2 settings), while the plain variant never resumes. Older profiles
// (chrome_124) are blocked by Cloudflare on the by-rest-id user lookups, so
// keep this on the newest profile.
const defaultProfile = "chrome_154_PSK"

// handshakeChrome maps the Chrome major of a tls-client profile to the newer
// Chrome measured with the same handshake, so the User-Agent and client hints
// name a current Chrome. A profile not listed names its own version. Measure
// again before adding an entry: older profiles do differ from current Chrome.
var handshakeChrome = map[string]string{"154": "158"}

// ValidateProfile checks a client_profile setting: empty (the default) or a
// chrome_ profile the library knows. The headers name Chrome (profileUA,
// chromeHints), so a Firefox, Safari or Brave handshake under them would tell
// x.com the client is not the browser it claims to be.
func ValidateProfile(name string) error {
	if name == "" || chromeProfile(name) {
		return nil
	}
	return fmt.Errorf("client_profile must be empty or a chrome_ profile tls-client knows, got %q", name)
}

// chromeProfile reports whether name is a chrome_ profile the library knows.
func chromeProfile(name string) bool {
	_, ok := profiles.MappedTLSClients[name]
	return ok && strings.HasPrefix(name, "chrome_")
}

// resolveProfile returns the tls-client profile name a session uses (e.g.
// "chrome_154"): name when it is a chrome_ profile the library knows, otherwise
// defaultProfile, so an empty, mistyped or non-Chrome setting still gets a
// handshake that matches the Chrome headers.
func resolveProfile(name string) string {
	if chromeProfile(name) {
		return name
	}
	if name != "" {
		logging.Warnf(context.Background(), "tls profile %q is not a known chrome_ profile; using %s", name, defaultProfile)
	}
	return defaultProfile
}

// profileUA returns the User-Agent for a resolved profile name. A chrome_N
// profile (with or without a suffix such as _PSK) gets the User-Agent of the
// Chrome that handshakes like it (handshakeChrome, else Chrome N), so the header
// and the handshake name the same browser. resolveProfile only returns chrome_
// names; any other name keeps defaultUA.
func profileUA(name string) string {
	rest, ok := strings.CutPrefix(name, "chrome_")
	if !ok {
		return defaultUA
	}
	major, _, _ := strings.Cut(rest, "_")
	if newer, ok := handshakeChrome[major]; ok {
		major = newer
	}
	return "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/" + major + ".0.0.0 Safari/537.36"
}

// Session is the shared upstream state: the x-client-transaction-id generator,
// the queryId overrides and the transports. Each account sends through its own
// impersonating client (accountClient), so cookies x.com sets for one account
// never travel with another's requests; client serves the credential-free
// tiers. Per-account auth cookies are supplied at request time.
type Session struct {
	client    tls_client.HttpClient // credential-free tiers
	pages     tls_client.HttpClient // jar-less client for page GETs
	syn       tls_client.HttpClient // HTTP/1.1 client for syndication profile pages
	synMu     sync.Mutex
	synUntil  time.Time                                   // no syndication profile request is sent before this time
	do        func(*http.Request) (*http.Response, error) // page GETs; pages.Do outside tests
	userAgent string
	txID      string // optional global override for x-client-transaction-id
	gen       *txGen

	// build makes a client with the session's TLS profile and timeout through
	// proxy, with or without a cookie jar. It is nil in sessions built for
	// tests, whose accounts all send through client.
	build  func(proxy string, jar bool) (tls_client.HttpClient, error)
	proxy  string // the Settings proxy
	acctMu sync.Mutex
	accts  map[int64]acctClient // per-account clients by account id

	mu         sync.RWMutex
	queryIDs   map[string]string   // op -> queryId overrides (auto-refreshed from the bundle)
	featSwitch map[string][]string // op -> feature-flag names the live bundle lists for it

	guestTok string    // cached guest token for the credential-free read tier
	guestExp time.Time // when the cached guest token is re-minted
	// guestMint is the running activation, nil when none runs.
	guestMint *guestMint

	homeAccount func() (Account, error) // account whose cookies load x.com/home

	chunks chunkCache // lazy chunk scans by URL, kept across queryId refreshes
}

// SetHomeAccount sets the source of the account whose cookies load x.com/home
// when x.com/i/jf/ does not serve the web client that the transaction-id and
// the queryId refresh read. On x.com/home that client goes only to a logged-in
// browser.
func (s *Session) SetHomeAccount(fn func() (Account, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.homeAccount = fn
}

func (s *Session) homeAccountSource() func() (Account, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.homeAccount
}

// SetQueryIDs replaces the queryId override map (from the DB or a bundle refresh).
func (s *Session) SetQueryIDs(ids map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.queryIDs = ids
}

// SetFeatureSwitches replaces the per-op feature-flag name map (from a bundle
// refresh). featuresFor uses it to add flags x.com introduced that ops.json lacks.
func (s *Session) SetFeatureSwitches(m map[string][]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.featSwitch = m
}

// queryID returns the override for op, or the embedded fallback.
func (s *Session) queryID(op, fallback string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if qid, ok := s.queryIDs[op]; ok && qid != "" {
		return qid
	}
	return fallback
}

// featuresFor returns the effective features for op: the embedded base plus any
// flag the live bundle lists for op but the base omits, defaulted to false, so a
// request carries every flag the web client sends. Measured on logged-in reads,
// guest reads and CreateList: x.com answers features with a flag missing, null
// values or no flags at all with data and no error code 336; a 336 reply still
// triggers a queryId refresh (classifyUpstream).
func (s *Session) featuresFor(op string, base map[string]any) map[string]any {
	s.mu.RLock()
	flags := s.featSwitch[op]
	s.mu.RUnlock()
	if len(flags) == 0 {
		return base
	}
	out := make(map[string]any, len(base)+len(flags))
	maps.Copy(out, base)
	for _, f := range flags {
		if _, ok := out[f]; !ok {
			out[f] = false
		}
	}
	return out
}

// NewSession builds the shared transport. proxy, userAgent and txID may be empty
// (they come from the settings table).
func NewSession(userAgent, proxy, txID, profile string) (*Session, error) {
	profile = resolveProfile(profile)
	if userAgent == "" {
		userAgent = profileUA(profile)
	}
	build := clientBuilder(profile)
	client, err := build(proxy, true)
	if err != nil {
		return nil, fmt.Errorf("build tls client: %w", err)
	}
	// Page GETs get their own client without a cookie jar: the home page is loaded
	// with one account's cookies, and a jar shared by every account would keep
	// what x.com sets in reply and send it with other accounts' requests.
	pages, err := build(proxy, false)
	if err != nil {
		return nil, fmt.Errorf("build page client: %w", err)
	}
	syn, err := tls_client.NewHttpClient(tls_client.NewNoopLogger(), synClientOptions(profile, proxy)...)
	if err != nil {
		return nil, fmt.Errorf("build syndication page client: %w", err)
	}
	s := &Session{client: client, pages: pages, syn: syn, do: pages.Do, userAgent: userAgent, txID: txID,
		build: build, proxy: proxy}
	s.gen = s.newTxGen()
	return s, nil
}

// newTxGen returns a transaction-id generator that reads its key through the
// page client. The key serves every later request, so no single one ends its
// load.
func (s *Session) newTxGen() *txGen {
	return newTxGen(
		func() (string, error) { return s.fetchHome(context.Background()) },
		func(url string) (string, error) { return s.fetchAsset(context.Background(), url) })
}

// clientBuilder returns the function that makes every upstream client of a
// session, so all of them present the same TLS profile and timeout.
func clientBuilder(profile string) func(proxy string, jar bool) (tls_client.HttpClient, error) {
	return func(proxy string, jar bool) (tls_client.HttpClient, error) {
		opts := clientOptions(profile, proxy)
		if jar {
			opts = append(opts, tls_client.WithCookieJar(tls_client.NewCookieJar()))
		}
		return tls_client.NewHttpClient(tls_client.NewNoopLogger(), opts...)
	}
}

// clientOptions are the options every upstream client of a session shares: the
// TLS profile, the timeout and the proxy.
func clientOptions(profile, proxy string) []tls_client.HttpClientOption {
	opts := []tls_client.HttpClientOption{
		// 60s (not 30s) so Grok's streamed reasoning replies finish; ordinary ops
		// return in under two seconds, so the higher ceiling never delays them.
		tls_client.WithTimeoutSeconds(60),
		tls_client.WithClientProfile(profiles.MappedTLSClients[profile]),
	}
	if proxy != "" {
		opts = append(opts, tls_client.WithProxyUrl(proxy))
	}
	return opts
}

// synClientOptions are the options of the client that reads syndication
// profile pages: the shared options over HTTP/1.1. x.com counts these pages
// per IP and per connection kind. Measured from one IP: the HTTP/2 Chrome
// client stayed refused with 429 past the reset x.com named, while the same
// page over HTTP/1.1 and a curl HTTP/2 request got 200 at the same time.
func synClientOptions(profile, proxy string) []tls_client.HttpClientOption {
	return append(clientOptions(profile, proxy), tls_client.WithForceHttp1())
}

// NewSessionWithClient builds a session that sends every API call through
// client with the pinned transaction id txID. It exists for tests in other
// packages, which answer for x.com with a fake client; the server uses
// NewSession.
func NewSessionWithClient(client tls_client.HttpClient, txID string) *Session {
	return &Session{client: client, syn: client, txID: txID}
}

// Account carries the per-request session cookies.
type Account struct {
	ID        int64
	Label     string
	AuthToken string
	CT0       string
	Proxy     string // the account's own proxy; empty sends through the Settings proxy
}

// cookie renders the Cookie header for an account.
func (s *Session) cookie(a Account) string {
	return fmt.Sprintf("auth_token=%s; ct0=%s", a.AuthToken, a.CT0)
}

// headers builds the headers the x.com web client sets on an account request.
// A non-empty txValue adds x-client-transaction-id (hardened ops need it).
// XClient.do adds the headers Chrome adds itself and Chrome's header order.
func (s *Session) headers(a Account, lang, txValue string) http.Header {
	h := http.Header{
		"authorization":             {"Bearer " + bearer},
		"x-csrf-token":              {a.CT0}, // double-submit: must equal the ct0 cookie
		"x-twitter-active-user":     {"yes"},
		"x-twitter-auth-type":       {"OAuth2Session"},
		"x-twitter-client-language": {lang},
		"content-type":              {"application/json"},
		"accept":                    {"*/*"},
		"referer":                   {"https://x.com/"},
		"origin":                    {"https://x.com"},
		"cookie":                    {s.cookie(a)},
		"user-agent":                {s.userAgent},
	}
	if txValue != "" {
		h["x-client-transaction-id"] = []string{txValue}
	}
	return h
}

// transactionID returns the x-client-transaction-id for a request and the gen of
// the key that made it. A configured global override wins and carries gen 0,
// because a pinned value has no key to rebuild; otherwise the id is generated at
// runtime from method+path.
func (s *Session) transactionID(method, path string) (string, int, error) {
	if s.txID != "" {
		return s.txID, 0, nil
	}
	return s.gen.TransactionID(method, path)
}

// rebuildTransactionKey asks for a new animation key after x.com refused an id
// of key gen, and reports whether a newer key is now in use. Gen 0 (a pinned or
// absent id) never rebuilds.
func (s *Session) rebuildTransactionKey(gen int) bool {
	return gen > 0 && s.gen.Rebuild(gen)
}
