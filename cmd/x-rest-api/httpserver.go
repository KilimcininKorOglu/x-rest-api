package main

import (
	"net/http"
	"time"

	"x-rest-api/internal/logging"
)

// connTimeouts bounds how long one client connection may stall.
type connTimeouts struct {
	header time.Duration // request headers
	read   time.Duration // headers and body
	write  time.Duration // one write of the reply
	idle   time.Duration // keep-alive wait for the next request
}

// clientTimeouts are the limits the server runs with. POST /v1/media extends
// the read limit for an authorised upload.
var clientTimeouts = connTimeouts{
	header: 10 * time.Second,
	read:   30 * time.Second,
	write:  2 * time.Minute,
	idle:   2 * time.Minute,
}

// newHTTPServer builds the server for handler on addr with the limits in t.
// It leaves WriteTimeout unset on purpose: that limit starts with the request,
// so it would drop the client of a handler that waits long for x.com, and the
// client would repeat a write x.com had already made. limitWrites bounds each
// write of the reply instead.
func newHTTPServer(addr string, handler http.Handler, t connTimeouts) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           limitWrites(handler, t.write),
		ReadHeaderTimeout: t.header,
		ReadTimeout:       t.read,
		IdleTimeout:       t.idle,
	}
}

// limitWrites gives the client limit to take each write of the reply, and the
// same time for what the server still buffers when next returns.
func limitWrites(next http.Handler, limit time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lw := &limitedWriter{ResponseWriter: w, limit: limit}
		next.ServeHTTP(lw, r)
		if err := lw.extend(); err != nil {
			logging.Warnf(logging.WithRequestID(r.Context(), w.Header().Get("X-Request-Id")), "set write deadline: %v", err)
		}
	})
}

// limitedWriter sets a new write deadline before every write.
type limitedWriter struct {
	http.ResponseWriter
	limit time.Duration
}

func (w *limitedWriter) extend() error {
	return http.NewResponseController(w.ResponseWriter).SetWriteDeadline(time.Now().Add(w.limit))
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if err := w.extend(); err != nil {
		return 0, err
	}
	return w.ResponseWriter.Write(p)
}

// Unwrap lets http.ResponseController reach the connection.
func (w *limitedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
