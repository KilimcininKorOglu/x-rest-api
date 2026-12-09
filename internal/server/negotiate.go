package server

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"x-rest-api/internal/openapi"
	"x-rest-api/internal/xapi"
)

// Media types a /v1 read answers with. The caller picks one with Accept.
const (
	mediaJSON = "application/json"
	mediaCSV  = openapi.MediaCSV
	mediaRSS  = openapi.MediaRSS
	mediaRaw  = openapi.MediaRaw
)

// countRange is the X-Count range of a route that reads a list: def when the
// header is absent, max the largest value taken. desc documents the header.
type countRange struct {
	def, max int
	desc     string
}

var (
	// listCount is the range of the reads that page through pageThrough.
	listCount = &countRange{defaultCount, maxCount, "Items to read, 1 to 200 (default 40). Each page asks x.com for 100 items and comes back whole, so a reply can hold more than X-Count (up to about 100 at a lower value); X-Next-Cursor continues after the last item returned."}
	// rawPageCount is the range of the raw reads that send X-Count to x.com as
	// the size of one page.
	rawPageCount = &countRange{defaultCount, 100, "Page size sent to x.com, 1 to 100 (default 40); the reply is that one page."}
)

// reqFormat is what the caller asked for in its headers, checked against the
// route before the handler runs.
type reqFormat struct {
	media string
	count int
}

// formatOf returns the request's checked format, or JSON with the default
// count for a request that did not pass through a route's negotiation.
func formatOf(r *http.Request) reqFormat {
	if f, ok := r.Context().Value(formatKey).(reqFormat); ok {
		return f
	}
	return reqFormat{media: mediaJSON, count: defaultCount}
}

// wantsRaw reports whether the caller asked for x.com's unparsed reply.
func wantsRaw(r *http.Request) bool { return formatOf(r).media == mediaRaw }

// cursorParam reads X-Cursor (empty = start from the top).
func cursorParam(r *http.Request) string { return strings.TrimSpace(r.Header.Get("X-Cursor")) }

// countParam returns the X-Count the route's negotiation checked.
func countParam(r *http.Request) int { return formatOf(r).count }

// negotiated wraps a route's handler: it picks the media type from Accept and
// reads X-Count against the route's range before any account is used, answering
// 406 or 400 when the request asks for what the route does not give.
func (rt apiRoute) negotiated() http.HandlerFunc {
	h := rt.Handler
	return func(w http.ResponseWriter, r *http.Request) {
		media, ok := pickMedia(r.Header.Get("Accept"), rt.Produces)
		if !ok {
			writeError(w, http.StatusNotAcceptable, "this route answers with "+strings.Join(rt.Produces, ", ")+" only")
			return
		}
		count, err := rt.Count.read(r.Header.Get("X-Count"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), formatKey, reqFormat{media: media, count: count})))
	}
}

// read checks an X-Count value against the range. A route without a range
// ignores the header.
func (c *countRange) read(raw string) (int, error) {
	if c == nil {
		return defaultCount, nil
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return c.def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > c.max {
		return 0, fmt.Errorf("X-Count must be a whole number from 1 to %d", c.max)
	}
	return n, nil
}

// mediaRange is one entry of an Accept header.
type mediaRange struct {
	typ string
	q   float64
}

// parseAccept splits an Accept header into its media ranges and q values. A
// range whose q does not parse gets q 0, so it accepts nothing.
func parseAccept(h string) []mediaRange {
	var out []mediaRange
	for part := range strings.SplitSeq(h, ",") {
		typ, params, _ := strings.Cut(part, ";")
		typ = strings.ToLower(strings.TrimSpace(typ))
		if typ == "" {
			continue
		}
		out = append(out, mediaRange{typ: typ, q: acceptQ(params)})
	}
	return out
}

// acceptQ reads the q parameter of one media range, 1 when absent.
func acceptQ(params string) float64 {
	for p := range strings.SplitSeq(params, ";") {
		k, v, _ := strings.Cut(strings.TrimSpace(p), "=")
		if strings.ToLower(k) != "q" {
			continue
		}
		q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil || q < 0 || q > 1 {
			return 0
		}
		return q
	}
	return 1
}

// rangeRank tells how specific a range is for offer: 3 for the exact type, 2
// for type/*, 1 for */*, 0 when it does not match.
func rangeRank(rng, offer string) int {
	switch {
	case rng == offer:
		return 3
	case rng == "*/*":
		return 1
	case strings.HasSuffix(rng, "/*") && strings.HasPrefix(offer, strings.TrimSuffix(rng, "*")):
		return 2
	}
	return 0
}

// offerQ is the q the most specific matching range gives offer, 0 when none
// matches.
func offerQ(ranges []mediaRange, offer string) float64 {
	best, q := 0, 0.0
	for _, rng := range ranges {
		if rank := rangeRank(rng.typ, offer); rank > best {
			best, q = rank, rng.q
		}
	}
	return q
}

// pickMedia chooses the offer the Accept header rates highest; on a tie the
// earlier offer wins. No Accept header takes the first offer. ok is false when
// the header accepts none of the offers.
func pickMedia(accept string, offers []string) (string, bool) {
	if strings.TrimSpace(accept) == "" {
		return offers[0], true
	}
	ranges := parseAccept(accept)
	pick, bestQ := "", 0.0
	for _, o := range offers {
		if q := offerQ(ranges, o); q > bestQ {
			pick, bestQ = o, q
		}
	}
	return pick, bestQ > 0
}

// produces lists the media types a route answers with. A write answers JSON
// only. A read answers JSON, plus CSV when its payload is a list of records,
// RSS when it is a tweet list, and x.com's raw reply when the row offers it.
func produces(rt apiRoute) []string {
	out := []string{mediaJSON}
	if rt.write {
		return out
	}
	if rt.Raw {
		out = append(out, mediaRaw)
	}
	t := reflect.TypeOf(rt.Response)
	if t != nil && t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Struct {
		out = append(out, mediaCSV)
	}
	if t == reflect.TypeFor[[]xapi.Tweet]() {
		out = append(out, mediaRSS)
	}
	return out
}
