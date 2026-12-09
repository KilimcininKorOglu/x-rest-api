package server

import (
	"fmt"
	"strconv"
	"time"

	"x-rest-api/internal/xapi"
)

// analyticsBody is the JSON body of POST /v1/me/analytics.
type analyticsBody struct {
	FromTime          string   `json:"from_time" doc:"Window start (ISO or epoch)."`
	ToTime            string   `json:"to_time" doc:"Window end (ISO or epoch)."`
	Granularity       string   `json:"granularity" doc:"Daily or Weekly (default Daily)."`
	Metrics           []string `json:"metrics" doc:"Metric names: Engagements, Impressions, ProfileVisits, Follows, Replies, Likes, Retweets, Bookmark, Share, UrlClicks, CreateTweet, CreateQuote, CreateReply, Unfollows (default all)."`
	VerifiedFollowers bool     `json:"verified_followers" doc:"Include the verified-follower breakdown."`
}

// params gives the granularity and metric list to send. x.com accepts Daily
// and Weekly, so an empty granularity is Daily; blank metric names are dropped
// instead of sent as metric "".
func (b analyticsBody) params() (granularity string, metrics []string) {
	granularity = b.Granularity
	if granularity == "" {
		granularity = "Daily"
	}
	return granularity, trimmed(b.Metrics)
}

// overviewBody is the JSON body of POST /v1/me/analytics/overview; both
// fields are optional.
type overviewBody struct {
	From string `json:"from" doc:"Start of the current window, RFC3339 or unix milliseconds (default 28 days before to)."`
	To   string `json:"to" doc:"End of the current window, RFC3339 or unix milliseconds (default now)."`
}

// window resolves the overview window, by default the 28 days up to now. A
// value that is neither RFC3339 nor unix milliseconds is an error, so a typo
// does not silently read the default window.
func (b overviewBody) window(now time.Time) (time.Time, time.Time, error) {
	to, err := parseTime("to", b.To, now.UTC())
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	from, err := parseTime("from", b.From, to.AddDate(0, 0, -28))
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return from, to, nil
}

// parseTime reads unix milliseconds or RFC3339; an empty value is def.
func parseTime(name, s string, def time.Time) (time.Time, error) {
	if s == "" {
		return def, nil
	}
	if ms, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.UnixMilli(ms).UTC(), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("%s must be RFC3339 or unix milliseconds; %q is neither", name, s)
}

// jobSearchBody is the JSON body of POST /v1/jobs/search; every field is
// optional.
type jobSearchBody struct {
	Keyword        string `json:"keyword" doc:"Search keyword."`
	Location       string `json:"location" doc:"Location name."`
	LocationID     string `json:"location_id" doc:"Location id from POST /v1/jobs/locations/search."`
	LocationType   string `json:"location_type" doc:"For example REMOTE."`
	Seniority      string `json:"seniority" doc:"Seniority level."`
	Company        string `json:"company" doc:"Company name."`
	EmploymentType string `json:"employment_type" doc:"For example FULL_TIME."`
	Industry       string `json:"industry" doc:"Industry."`
}

// filter maps the body onto xapi.JobSearchFilter.
func (b jobSearchBody) filter() xapi.JobSearchFilter {
	return xapi.JobSearchFilter{
		Keyword:        b.Keyword,
		LocationID:     b.LocationID,
		Location:       b.Location,
		LocationType:   b.LocationType,
		SeniorityLevel: b.Seniority,
		CompanyName:    b.Company,
		EmploymentType: b.EmploymentType,
		Industry:       b.Industry,
	}
}

// jobLocationsBody is the JSON body of POST /v1/jobs/locations/search.
type jobLocationsBody struct {
	Query string `json:"query" doc:"Location query."`
}
