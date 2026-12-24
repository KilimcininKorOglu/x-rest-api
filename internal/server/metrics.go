package server

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/logging"
	"x-rest-api/internal/store"
	"x-rest-api/internal/xapi"
)

// metricsContentType is the Prometheus text exposition format.
const metricsContentType = "text/plain; version=0.0.4; charset=utf-8"

// durationBuckets are the upper bounds of the request duration histogram, in
// seconds. One x.com read takes about a second; a read that pages or moves
// through accounts takes many.
var durationBuckets = [...]float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}

// processStart is when the server process started.
var processStart = time.Now()

type routeKey struct{ route, method string }

type answerKey struct {
	routeKey
	status string
}

type upstreamKey struct{ operation, status string }

// histogram counts the durations of one route. buckets[i] counts those at or
// below durationBuckets[i], as the format wants it.
type histogram struct {
	buckets [len(durationBuckets)]uint64
	count   uint64
	sum     float64
}

func (h *histogram) observe(seconds float64) {
	for i, bound := range durationBuckets {
		if seconds <= bound {
			h.buckets[i]++
		}
	}
	h.count++
	h.sum += seconds
}

// metrics holds the counters /metrics reports, from the start of the process.
// The zero value is ready to use. Every label value comes from a closed set, so
// a caller cannot add series.
type metrics struct {
	mu               sync.Mutex
	requests         map[answerKey]uint64
	durations        map[routeKey]*histogram
	upstream         map[upstreamKey]uint64
	refreshSuccesses uint64
	refreshFailures  uint64
	logFailures      uint64
}

// request counts one answered request.
func (m *metrics) request(k routeKey, status int, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.requests == nil {
		m.requests, m.durations = map[answerKey]uint64{}, map[routeKey]*histogram{}
	}
	m.requests[answerKey{k, strconv.Itoa(status)}]++
	h := m.durations[k]
	if h == nil {
		h = &histogram{}
		m.durations[k] = h
	}
	h.observe(d.Seconds())
}

// upstreamError counts err when x.com refused the request (its HTTP status) or
// never answered it (none). Any other error is not x.com's, and a refusal the
// session gave without a request is not a new one.
func (m *metrics) upstreamError(op string, err error) {
	k := upstreamKey{operation: op, status: "none"}
	if up := asUpstream(err); up != nil {
		if up.Unsent {
			return
		}
		k = upstreamKey{operation: lockOp(op, up), status: strconv.Itoa(up.Status)}
	} else if _, ok := errors.AsType[*xapi.TransportError](err); !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.upstream == nil {
		m.upstream = map[upstreamKey]uint64{}
	}
	m.upstream[k]++
}

// refresh counts one queryId refresh by its result.
func (m *metrics) refresh(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.refreshFailures++
		return
	}
	m.refreshSuccesses++
}

// logFailure counts one request log row that could not be written.
func (m *metrics) logFailure() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.logFailures++
}

// observeRequests counts and times every request of the server. The route label
// is the pattern chi matched, never the path, which can hold a feed token.
func (s *Server) observeRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(rec, r)
		s.metrics.request(routeKey{routeLabel(r), methodLabel(r.Method)}, rec.status, time.Since(start))
	})
}

// routeLabel names the matched route. chi fills the route context while it
// serves, so the pattern is complete only after the handler returned.
func routeLabel(r *http.Request) string {
	if p := chi.RouteContext(r.Context()).RoutePattern(); p != "" {
		return p
	}
	return "unmatched"
}

// methodLabel is the method when a route can have it, else "other": a client
// can send any word as its method.
func methodLabel(method string) string {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return method
	}
	return "other"
}

// serveMetrics answers GET /metrics. The reply is built before it is sent, so a
// database error is a 500 and never a part of the numbers.
func (s *Server) serveMetrics(w http.ResponseWriter, r *http.Request) {
	pool, err := s.poolGauges()
	if err != nil {
		logging.Errorf(r.Context(), "metrics: read the account pool: %v", err)
		writeError(w, http.StatusInternalServerError, "the account pool cannot be read")
		return
	}
	var e exposition
	s.metrics.write(&e)
	pool.write(&e)
	writeProcess(&e)
	w.Header().Set("Content-Type", metricsContentType)
	if _, err := io.WriteString(w, strings.Join(e.lines, "\n")+"\n"); err != nil {
		logging.Warnf(r.Context(), "metrics: write reply: %v", err)
	}
}

// poolGauges is the state of the account pool at one scrape.
type poolGauges struct {
	ready, disabled, capped int
	locks                   map[string]int // ready accounts that rest, per operation
}

// poolGauges reads the inputs rotation decides from. Each account is in one
// state, and only a ready one counts as resting, so ready minus the locks of an
// operation is the number of accounts that can serve it now.
func (s *Server) poolGauges() (poolGauges, error) {
	g := poolGauges{locks: map[string]int{}}
	accts, err := s.store.ListAccounts()
	if err != nil {
		return g, err
	}
	locks, err := s.store.ActiveLocksByAccount()
	if err != nil {
		return g, err
	}
	limit, err := s.store.SettingInt(store.SettingDailyRequestLimit)
	if err != nil {
		return g, err
	}
	now := time.Now()
	for _, a := range accts {
		switch {
		case !a.Enabled:
			g.disabled++
		case store.OverDailyCap(a, limit, now):
			g.capped++
		default:
			g.ready++
			for _, l := range locks[a.ID] {
				g.locks[l.Op]++
			}
		}
	}
	return g, nil
}

func (g poolGauges) write(e *exposition) {
	e.family("x_rest_api_accounts", "gauge", "Accounts by state; ready ones can serve reads.")
	e.sample("x_rest_api_accounts", g.ready, "state", "ready")
	e.sample("x_rest_api_accounts", g.capped, "state", "daily_cap")
	e.sample("x_rest_api_accounts", g.disabled, "state", "disabled")
	e.family("x_rest_api_account_locks", "gauge", "Ready accounts that rest on an operation.")
	for _, op := range slices.Sorted(maps.Keys(g.locks)) {
		e.sample("x_rest_api_account_locks", g.locks[op], "operation", op)
	}
}

func (m *metrics) write(e *exposition) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writeRequests(e)
	e.family("x_rest_api_upstream_errors_total", "counter", "Requests x.com refused, by its HTTP status, or never answered (none).")
	for _, k := range sortedKeys(m.upstream, func(k upstreamKey) []string { return []string{k.operation, k.status} }) {
		e.sample("x_rest_api_upstream_errors_total", m.upstream[k], "operation", k.operation, "status", k.status)
	}
	e.family("x_rest_api_queryid_refreshes_total", "counter", "Finished queryId refreshes by result.")
	e.sample("x_rest_api_queryid_refreshes_total", m.refreshSuccesses, "result", "success")
	e.sample("x_rest_api_queryid_refreshes_total", m.refreshFailures, "result", "failure")
	e.family("x_rest_api_request_log_failures_total", "counter", "Request log rows that could not be written.")
	e.sample("x_rest_api_request_log_failures_total", m.logFailures)
}

// writeRequests writes the request counter and histogram. The caller holds m.mu.
func (m *metrics) writeRequests(e *exposition) {
	e.family("x_rest_api_http_requests_total", "counter", "Answered HTTP requests.")
	for _, k := range sortedKeys(m.requests, func(k answerKey) []string { return []string{k.route, k.method, k.status} }) {
		e.sample("x_rest_api_http_requests_total", m.requests[k], "route", k.route, "method", k.method, "status", k.status)
	}
	const name = "x_rest_api_http_request_duration_seconds"
	e.family(name, "histogram", "Time to answer an HTTP request.")
	for _, k := range sortedKeys(m.durations, func(k routeKey) []string { return []string{k.route, k.method} }) {
		h := m.durations[k]
		for i, bound := range durationBuckets {
			e.sample(name+"_bucket", h.buckets[i], "route", k.route, "method", k.method, "le", fmt.Sprint(bound))
		}
		e.sample(name+"_bucket", h.count, "route", k.route, "method", k.method, "le", "+Inf")
		e.sample(name+"_sum", h.sum, "route", k.route, "method", k.method)
		e.sample(name+"_count", h.count, "route", k.route, "method", k.method)
	}
}

// writeProcess writes the runtime state under the names every Go exporter uses.
func writeProcess(e *exposition) {
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	e.family("go_goroutines", "gauge", "Goroutines that exist now.")
	e.sample("go_goroutines", runtime.NumGoroutine())
	e.family("go_memstats_heap_alloc_bytes", "gauge", "Bytes of allocated heap objects.")
	e.sample("go_memstats_heap_alloc_bytes", mem.HeapAlloc)
	e.family("go_memstats_sys_bytes", "gauge", "Bytes of memory obtained from the system.")
	e.sample("go_memstats_sys_bytes", mem.Sys)
	e.family("process_start_time_seconds", "gauge", "Start time of the process, in Unix seconds.")
	e.sample("process_start_time_seconds", processStart.Unix())
}

// exposition collects the lines of a reply in the Prometheus text format.
type exposition struct{ lines []string }

// family starts a metric. Its samples must follow before the next family.
func (e *exposition) family(name, kind, help string) {
	e.lines = append(e.lines, "# HELP "+name+" "+help, "# TYPE "+name+" "+kind)
}

// labelEscaper escapes a label value as the format asks.
var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

// sample adds one value; labels are name and value pairs.
func (e *exposition) sample(name string, value any, labels ...string) {
	var pairs []string
	for i := 0; i+1 < len(labels); i += 2 {
		pairs = append(pairs, labels[i]+`="`+labelEscaper.Replace(labels[i+1])+`"`)
	}
	if len(pairs) > 0 {
		name += "{" + strings.Join(pairs, ",") + "}"
	}
	e.lines = append(e.lines, fmt.Sprintf("%s %v", name, value))
}

// sortedKeys returns the keys of m ordered by their label values, so two
// scrapes list the series in the same order.
func sortedKeys[K comparable, V any](m map[K]V, labels func(K) []string) []K {
	return slices.SortedFunc(maps.Keys(m), func(a, b K) int {
		return cmp.Compare(strings.Join(labels(a), "\x00"), strings.Join(labels(b), "\x00"))
	})
}
