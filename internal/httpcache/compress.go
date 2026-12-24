package httpcache

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5/middleware"
)

// gzipLevel is the level chi suggests: most of the gain for little CPU time.
const gzipLevel = 5

// Compress sends the text replies of next with gzip to a client that accepts
// it. Do not put a page behind a session cookie under it: the size of a
// compressed page that holds a secret and echoes input gives the secret away
// (BREACH).
func Compress(next http.Handler) http.Handler {
	zipped := middleware.Compress(gzipLevel, "text/*", "application/*")(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A 304 and a HEAD need it too, and chi names it only on a reply it
		// compresses, where it then stands twice.
		w.Header().Add("Vary", "Accept-Encoding")
		if takesGzip(r.Header) {
			zipped.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// takesGzip reports whether the reply may be sent with gzip. chi's own check
// ignores a q of 0, which refuses an encoding, and offers deflate, which clients
// read in two ways. A part of a file is sent as it is, because its range counts
// the bytes of the plain file.
func takesGzip(h http.Header) bool {
	if h.Get("Range") != "" {
		return false
	}
	for part := range strings.SplitSeq(h.Get("Accept-Encoding"), ",") {
		name, params, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") {
			continue
		}
		q, err := strconv.ParseFloat(strings.TrimPrefix(strings.TrimSpace(params), "q="), 64)
		return err != nil || q > 0
	}
	return false
}
