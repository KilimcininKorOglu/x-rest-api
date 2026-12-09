package xapi

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
)

// trendsBase is the REST 1.1 path of x.com's place trends. Measured: a
// guest token gets the same replies, with 15 reads per 15 minutes per token;
// an account gets 180 for place and 75 for available and closest.
const trendsBase = "https://x.com/i/api/1.1/trends/"

// TrendLocation is one place x.com keeps trends for. WOEID is the Yahoo place
// id that PlaceTrends takes; 1 is worldwide.
type TrendLocation struct {
	WOEID       int64  `json:"woeid"`
	Name        string `json:"name"`
	PlaceType   string `json:"place_type,omitempty"` // Supername, Country or Town
	Country     string `json:"country,omitempty"`
	CountryCode string `json:"country_code,omitempty"`
	ParentID    int64  `json:"parent_id,omitempty"` // the WOEID of the country of a town
}

// PlaceTrends is the trend list x.com keeps for one place.
type PlaceTrends struct {
	Location TrendLocation `json:"location"`
	AsOf     string        `json:"as_of"` // when x.com wrote this reply
	Trends   []PlaceTrend  `json:"trends"`
}

// PlaceTrend is one trend of a place.
type PlaceTrend struct {
	Name        string `json:"name"`
	Query       string `json:"query"`        // the exact search term, decoded
	TweetVolume *int   `json:"tweet_volume"` // x.com's post count; null when x.com gives none
}

// wireLocation is a place as trends/available and trends/closest send it.
type wireLocation struct {
	WOEID     int64  `json:"woeid"`
	Name      string `json:"name"`
	PlaceType struct {
		Name string `json:"name"`
	} `json:"placeType"`
	Country     string `json:"country"`
	CountryCode string `json:"countryCode"`
	ParentID    int64  `json:"parentid"`
}

// wirePlace is one element of the trends/place reply.
type wirePlace struct {
	Trends []struct {
		Name   string `json:"name"`
		Query  string `json:"query"`
		Volume *int   `json:"tweet_volume"`
	} `json:"trends"`
	AsOf      string `json:"as_of"`
	Locations []struct {
		Name  string `json:"name"`
		WOEID int64  `json:"woeid"`
	} `json:"locations"`
}

// PlaceTrends returns the trends of the place with this WOEID (REST 1.1
// trends/place). excludeHashtags leaves hashtag trends out. x.com answers a
// WOEID it has no trends for with 404 code 34, which is ErrNotFound here, so
// the account is not locked for a caller's mistake.
func (c *XClient) PlaceTrends(woeid string, excludeHashtags bool) (*PlaceTrends, error) {
	params := url.Values{"id": {woeid}}
	if excludeHashtags {
		params.Set("exclude", "hashtags")
	}
	var reply []wirePlace
	err := c.callGetJSON("TrendsPlace", trendsBase+"place.json", params, &reply)
	if pageMissing(err) || (err == nil && len(reply) == 0) {
		return nil, fmt.Errorf("TrendsPlace: %w: x.com has no trends for WOEID %s", ErrNotFound, woeid)
	}
	if err != nil {
		return nil, err
	}
	return reply[0].placeTrends()
}

// placeTrends maps one trends/place element. x.com sends each query
// percent-encoded with + for a space; a query that does not decode is an
// error.
func (p wirePlace) placeTrends() (*PlaceTrends, error) {
	out := &PlaceTrends{AsOf: p.AsOf, Trends: make([]PlaceTrend, 0, len(p.Trends))}
	if len(p.Locations) > 0 {
		out.Location = TrendLocation{WOEID: p.Locations[0].WOEID, Name: p.Locations[0].Name}
	}
	for _, t := range p.Trends {
		q, err := url.QueryUnescape(t.Query)
		if err != nil {
			return nil, fmt.Errorf("TrendsPlace: query of trend %q: %w", t.Name, err)
		}
		out.Trends = append(out.Trends, PlaceTrend{Name: t.Name, Query: q, TweetVolume: t.Volume})
	}
	return out, nil
}

// TrendLocations returns every place x.com keeps trends for (REST 1.1
// trends/available), in x.com's order, in one reply.
func (c *XClient) TrendLocations() ([]TrendLocation, error) {
	return c.trendLocations("TrendsAvailable", "available.json", nil)
}

// ClosestTrendLocations returns the place x.com keeps trends for that is
// closest to the coordinates (REST 1.1 trends/closest). x.com answers
// coordinates out of range with 400 code 3; the caller checks them first.
func (c *XClient) ClosestTrendLocations(lat, long float64) ([]TrendLocation, error) {
	params := url.Values{
		"lat":  {strconv.FormatFloat(lat, 'f', -1, 64)},
		"long": {strconv.FormatFloat(long, 'f', -1, 64)},
	}
	return c.trendLocations("TrendsClosest", "closest.json", params)
}

// trendLocations reads a list of places from one trends endpoint.
func (c *XClient) trendLocations(op, file string, params url.Values) ([]TrendLocation, error) {
	var reply []wireLocation
	if err := c.callGetJSON(op, trendsBase+file, params, &reply); err != nil {
		return nil, err
	}
	out := make([]TrendLocation, 0, len(reply))
	for _, l := range reply {
		out = append(out, TrendLocation{
			WOEID: l.WOEID, Name: l.Name, PlaceType: l.PlaceType.Name,
			Country: l.Country, CountryCode: l.CountryCode, ParentID: l.ParentID,
		})
	}
	return out, nil
}

// pageMissing reports whether err is x.com's 404 code 34 ("Sorry, that page
// does not exist").
func pageMissing(err error) bool {
	var up *UpstreamError
	return errors.As(err, &up) && up.Status == 404 && up.Code == 34
}
