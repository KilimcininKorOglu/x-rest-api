package server

import (
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/openapi"
	"x-rest-api/internal/xapi"
)

// placeTrendParams documents GET /v1/trends/place/{woeid}.
var placeTrendParams = []openapi.Param{
	{Name: "exclude", In: "query", Type: "string", Desc: "hashtags leaves hashtag trends out. No other value is taken."},
}

// closestParams documents GET /v1/trends/locations/closest.
var closestParams = []openapi.Param{
	{Name: "lat", In: "query", Type: "string", Required: true, Desc: "Latitude in degrees, -90 to 90."},
	{Name: "long", In: "query", Type: "string", Required: true, Desc: "Longitude in degrees, -180 to 180."},
}

// placeTrends serves the trends of one place. A WOEID that is not a number and
// an exclude value x.com does not take get 400 before any account is used;
// x.com ignores an exclude value it does not know without a word.
func (s *Server) placeTrends(w http.ResponseWriter, r *http.Request) {
	woeid := chi.URLParam(r, "woeid")
	if !validID(woeid) {
		fail(w, r, fmt.Errorf("woeid must be a numeric place id; %q is not one: %w", woeid, xapi.ErrBadInput))
		return
	}
	hashtags, err := excludeHashtags(r)
	if err != nil {
		fail(w, r, err)
		return
	}
	s.serveRead(w, r, false, "TrendsPlace", func(c *xapi.XClient) (any, string, error) {
		t, err := c.PlaceTrends(woeid, hashtags)
		return t, "", err
	})
}

// excludeHashtags reads ?exclude=, which takes only hashtags.
func excludeHashtags(r *http.Request) (bool, error) {
	switch v := r.URL.Query().Get("exclude"); v {
	case "":
		return false, nil
	case "hashtags":
		return true, nil
	default:
		return false, fmt.Errorf("exclude takes only hashtags; %q is not taken: %w", v, xapi.ErrBadInput)
	}
}

// trendLocations serves every place x.com keeps trends for.
func (s *Server) trendLocations(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "TrendsAvailable", func(c *xapi.XClient) (any, string, error) {
		l, err := c.TrendLocations()
		return asRead(l, "", err)
	})
}

// closestTrendLocations serves the trend place closest to ?lat= and ?long=.
// Coordinates out of range get 400 before any account is used.
func (s *Server) closestTrendLocations(w http.ResponseWriter, r *http.Request) {
	lat, err := coordinate(r, "lat", 90)
	if err != nil {
		fail(w, r, err)
		return
	}
	long, err := coordinate(r, "long", 180)
	if err != nil {
		fail(w, r, err)
		return
	}
	s.serveRead(w, r, false, "TrendsClosest", func(c *xapi.XClient) (any, string, error) {
		l, err := c.ClosestTrendLocations(lat, long)
		return asRead(l, "", err)
	})
}

// coordinate reads a query value as degrees from -limit to limit. A missing
// value, a value that is not a number, NaN and infinity are ErrBadInput.
func coordinate(r *http.Request, name string, limit float64) (float64, error) {
	raw := r.URL.Query().Get(name)
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || v < -limit || v > limit {
		return 0, fmt.Errorf("%s must be a number from %g to %g; %q is not: %w", name, -limit, limit, raw, xapi.ErrBadInput)
	}
	return v, nil
}
