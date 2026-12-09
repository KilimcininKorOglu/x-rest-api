package server

import (
	"fmt"
	"math"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"x-rest-api/internal/xapi"
)

// placeTrends serves the trends of one place: every trend on
// /v1/trends/locations/{woeid}, hashtag trends left out on
// /without-hashtags. A WOEID that is not a number gets 400 before any account
// is used.
func (s *Server) placeTrends(excludeHashtags bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		woeid := chi.URLParam(r, "woeid")
		if !validID(woeid) {
			fail(w, r, fmt.Errorf("woeid must be a numeric place id; %q is not one: %w", woeid, xapi.ErrBadInput))
			return
		}
		s.serveRead(w, r, false, "TrendsPlace", func(c *xapi.XClient) (any, string, error) {
			t, err := c.PlaceTrends(woeid, excludeHashtags)
			return t, "", err
		})
	}
}

// trendLocations serves every place x.com keeps trends for.
func (s *Server) trendLocations(w http.ResponseWriter, r *http.Request) {
	s.serveRead(w, r, false, "TrendsAvailable", func(c *xapi.XClient) (any, string, error) {
		l, err := c.TrendLocations()
		return asRead(l, "", err)
	})
}

// closestTrendLocations serves the trend place closest to the {lat} and {long}
// path values. Coordinates out of range get 400 before any account is used.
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

// coordinate reads the {name} path value as degrees from -limit to limit. A
// value that is not a number, NaN and infinity are ErrBadInput.
func coordinate(r *http.Request, name string, limit float64) (float64, error) {
	raw := chi.URLParam(r, name)
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || v < -limit || v > limit {
		return 0, fmt.Errorf("%s must be a number from %g to %g; %q is not: %w", name, -limit, limit, raw, xapi.ErrBadInput)
	}
	return v, nil
}
