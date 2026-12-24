package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"net/http"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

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
// it where chi's logger and saveLog read it. chi's own middleware takes the id a
// caller sends, so a caller could write into the logs, and its ids name the host.
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// #nosec G404 -- the id finds a log line; it protects nothing.
		id := fmt.Sprintf("%016x", rand.Uint64())
		w.Header().Set("X-Request-Id", id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), middleware.RequestIDKey, id)))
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
		RequestID:      middleware.GetReqID(r.Context()),
	}
	if ri.logPath != "" {
		l.Path = ri.logPath
	}
	if err := s.store.InsertLog(l); err != nil {
		// Logging must not break the request path; report and continue.
		s.metrics.logFailure()
		log.Printf("server: no log row for %s %q, status %d, API key %d: %v", l.Method, l.Path, l.Status, ri.apiKey.ID, err)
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
			log.Printf("server: look up an API key: %v", err)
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
		s.markAPIKeyUsed(key.ID)
		next.ServeHTTP(w, r)
	})
}

// accessLogger is chi's request logger writing to s.accessLog, with the token
// of a feed address left out.
func (s *Server) accessLogger() func(http.Handler) http.Handler {
	base := &middleware.DefaultLogFormatter{
		Logger:  log.New(s.accessLog, "", log.LstdFlags),
		NoColor: runtime.GOOS == "windows",
	}
	return middleware.RequestLogger(feedRedactor{base})
}

// feedRedactor logs a request to a feed address as /feeds/{token}: the token
// opens the feed without an API key, so it must not reach the logs. The check
// reads the cleaned, decoded path, so //feeds/x and %66eeds/x are caught too.
type feedRedactor struct{ middleware.LogFormatter }

func (f feedRedactor) NewLogEntry(r *http.Request) middleware.LogEntry {
	if strings.HasPrefix(path.Clean("/"+r.URL.Path), "/feeds/") {
		r = r.Clone(r.Context())
		r.RequestURI = feedLogPath
	}
	return f.LogFormatter.NewLogEntry(r)
}

// clientIP extracts the remote IP without the port.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
