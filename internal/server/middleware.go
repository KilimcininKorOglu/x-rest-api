package server

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"x-rest-api/internal/logging"
	"x-rest-api/internal/store"
)

// statusRecorder captures the response status code for logging.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the connection.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// requestID gives each request a random id, sends it in X-Request-Id and stores
// it where the server log and saveLog read it. chi's own middleware takes the id a
// caller sends, so a caller could write into the logs, and its ids name the host.
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// #nosec G404 -- the id finds a log line; it protects nothing.
		id := fmt.Sprintf("%016x", rand.Uint64())
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(logging.WithRequestID(r.Context(), id)))
	})
}

// requestLog wraps the /v1 and feed handlers, timing them and recording one row
// per request that belongs to an API key.
func (s *Server) requestLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r, ri := withReqInfo(r)
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		start := time.Now()
		next.ServeHTTP(rec, r)
		s.saveLog(r, ri, rec.status, time.Since(start))
	})
}

// saveLog persists one request row from the collected reqInfo. A request without
// a valid key gets none, or anyone who reaches the port could fill the disk; it
// shows in the access log.
func (s *Server) saveLog(r *http.Request, ri *reqInfo, status int, dur time.Duration) {
	if ri.apiKey == nil {
		return
	}
	l := store.RequestLog{
		Method:         r.Method,
		Path:           r.URL.Path,
		Query:          r.URL.RawQuery,
		Status:         status,
		DurationMS:     dur.Milliseconds(),
		RemoteIP:       clientIP(r),
		APIKeyID:       &ri.apiKey.ID,
		AccountID:      ri.accountID,
		UpstreamStatus: ri.upstreamStatus,
		Error:          ri.errMsg,
		RequestID:      logging.RequestID(r.Context()),
	}
	if ri.logPath != "" {
		l.Path = ri.logPath
	}
	if err := s.store.InsertLog(l); err != nil {
		// Logging must not break the request path; report and continue.
		s.metrics.logFailure()
		logging.Errorf(r.Context(), "server: no log row for %s %q, status %d, API key %d: %v", l.Method, l.Path, l.Status, ri.apiKey.ID, err)
	}
}

// queryGuard refuses every request whose URL carries a query string. Every
// /v1 input travels in the path, a header or the JSON body, so a query value
// would otherwise be dropped without a word.
func queryGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuseQuery(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// refuseQuery answers 400 and reports true when the URL has a query string,
// a bare "?" included.
func refuseQuery(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.RawQuery == "" && !r.URL.ForceQuery {
		return false
	}
	writeError(w, http.StatusBadRequest, "query strings are not accepted")
	return true
}

// unknownRoute answers a path no route of /v1 has.
func unknownRoute(w http.ResponseWriter, _ *http.Request) {
	writeError(w, http.StatusNotFound, "no such endpoint: /openapi.json lists every one")
}

// wrongMethod answers a path of routes that does not take the request's method,
// and names the ones it takes in Allow (RFC 9110, section 15.5.6). chi sets that
// header only in its own handler, which sends no body.
func wrongMethod(routes chi.Routes) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := chi.RouteContext(r.Context()).RoutePath
		var allowed []string
		for _, m := range []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
			if routes.Match(chi.NewRouteContext(), m, path) {
				allowed = append(allowed, m)
			}
		}
		methods := strings.Join(allowed, ", ")
		w.Header().Set("Allow", methods)
		writeError(w, http.StatusMethodNotAllowed, "this endpoint does not take "+r.Method+"; it takes "+methods)
	}
}

// apiKeyAuth requires a valid, enabled Bearer key and records it on the request.
// A key the database could not be asked about is a 503, not a 401: the caller
// must repeat the request, not give up its key.
func (s *Server) apiKeyAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := strings.TrimSpace(r.Header.Get("Authorization"))
		const p = "Bearer "
		if !strings.HasPrefix(raw, p) {
			writeError(w, http.StatusUnauthorized, "missing Authorization Bearer key")
			return
		}
		key, err := s.store.GetAPIKeyByKey(strings.TrimSpace(raw[len(p):]))
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			logging.Errorf(r.Context(), "server: look up an API key: %v", err)
			writeError(w, http.StatusServiceUnavailable, "the server could not read its API keys; try again later")
			return
		}
		if err != nil || !key.Enabled {
			writeError(w, http.StatusUnauthorized, "invalid or disabled API key")
			return
		}
		if ri := getReqInfo(r); ri != nil {
			ri.apiKey = &key
		}
		s.markAPIKeyUsed(r.Context(), key.ID)
		next.ServeHTTP(w, r)
	})
}

// accessLogger writes one line per request to s.accessLog, in the form of the
// server log.
func (s *Server) accessLogger() func(http.Handler) http.Handler {
	return middleware.RequestLogger(accessFormatter{slog.New(slog.NewTextHandler(s.accessLog, nil))})
}

// accessFormatter starts the access log line of a request. It logs a request to
// a feed address as /feeds/{token}: the token opens the feed without an API key,
// so it must not reach the logs. The check reads the cleaned, decoded path, so
// //feeds/x and %66eeds/x are caught too.
type accessFormatter struct{ log *slog.Logger }

func (f accessFormatter) NewLogEntry(r *http.Request) middleware.LogEntry {
	uri := r.RequestURI
	if strings.HasPrefix(path.Clean("/"+r.URL.Path), "/feeds/") {
		uri = feedLogPath
	}
	return accessEntry{f.log.With("method", r.Method, "uri", uri, "remote_ip", clientIP(r),
		logging.RequestIDKey, logging.RequestID(r.Context()))}
}

// accessEntry ends the access log line. A 5xx is an error: the server or x.com
// did not do what the request asked.
type accessEntry struct{ log *slog.Logger }

func (e accessEntry) Write(status, bytes int, _ http.Header, elapsed time.Duration, _ any) {
	status = cmp.Or(status, http.StatusOK) // net/http sends 200 for a handler that wrote nothing
	level := slog.LevelInfo
	if status >= http.StatusInternalServerError {
		level = slog.LevelError
	}
	e.log.Log(context.Background(), level, "request", "status", status, "bytes", bytes, "duration_ms", elapsed.Milliseconds())
}

// Panic logs a panic of a handler. chi's Recoverer calls it and logs nothing
// itself.
func (e accessEntry) Panic(v any, stack []byte) {
	e.log.Error("panic", "cause", fmt.Sprint(v), "stack", string(stack))
}

// clientIP extracts the remote IP without the port.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
