package server

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// Path selectors. A selector with a default is two routes: the bare path takes
// the default and a /{value} segment or a fixed suffix picks another value, so
// no read takes a query string.

// pathText returns the {name} path value decoded exactly once. chi routes on
// r.URL.RawPath when Go keeps one (the request escaped a byte Go's own encoding
// leaves bare, such as %2F or %27), and then every path value is still
// escaped. Otherwise chi routes on the decoded r.URL.Path, and a second decode
// would turn %2541 into A or fail on a bare %.
func pathText(r *http.Request, name string) (string, error) {
	v := chi.URLParam(r, name)
	if r.URL.RawPath == "" {
		return v, nil
	}
	s, err := url.PathUnescape(v)
	if err != nil {
		return "", fmt.Errorf("%s is not a valid escaped path segment: %w", name, xapi.ErrBadInput)
	}
	return s, nil
}

// pathLang reads the {lang} path value trimmed and lowercased; "" on a route
// without it, which means English.
func pathLang(r *http.Request) string {
	return strings.ToLower(strings.TrimSpace(chi.URLParam(r, "lang")))
}

// replyRankings maps the {sort} value of /v1/tweets/{tweetId}/replies/{sort} to
// x.com's rankingMode, which must be capitalized: a lowercase value gets an
// empty timeline.
var replyRankings = map[string]string{"relevance": "Relevance", "recency": "Recency", "likes": "Likes"}

// replyRanking returns the rankingMode for the {sort} path value: "" on the
// bare /replies route, which sends none and gets x.com's default (relevance).
// ok is false for a value outside replyRankings.
func replyRanking(r *http.Request) (mode string, ok bool) {
	sort := chi.URLParam(r, "sort")
	if sort == "" {
		return "", true
	}
	mode, ok = replyRankings[sort]
	return mode, ok
}
