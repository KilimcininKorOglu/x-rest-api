package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"x-rest-api/internal/xapi"
)

// searchFilterBody is the JSON body of the tweet and people searches. q or
// any one filter is required; the filters render into x.com's rawQuery
// operator string.
type searchFilterBody struct {
	Q               string   `json:"q" doc:"Raw query, kept verbatim; combined with the filters below. q or any one filter is required."`
	AllWords        []string `json:"all_words" doc:"Words that must all appear (AND)."`
	AnyWords        []string `json:"any_words" doc:"Words of which any may appear (OR)."`
	ExactPhrases    []string `json:"exact_phrases" doc:"Exact phrases (quoted)."`
	ExcludeWords    []string `json:"exclude_words" doc:"Words to exclude (-term)."`
	Hashtags        []string `json:"hashtags" doc:"Hashtags (OR); # optional."`
	ExcludeHashtags []string `json:"exclude_hashtags" doc:"Hashtags to exclude."`
	From            []string `json:"from" doc:"Authors (from:)."`
	To              []string `json:"to" doc:"Reply targets (to:)."`
	Mention         []string `json:"mention" doc:"Mentioned users (@)."`
	Lang            string   `json:"lang" doc:"Language code (lang:)."`
	TweetType       string   `json:"tweet_type" doc:"all, originals_only, replies_only, retweets_only, exclude_replies or exclude_retweets."`
	Verified        bool     `json:"verified" doc:"filter:verified."`
	BlueVerified    bool     `json:"blue_verified" doc:"filter:blue_verified."`
	HasImages       bool     `json:"has_images" doc:"filter:images."`
	HasVideos       bool     `json:"has_videos" doc:"filter:videos."`
	HasLinks        bool     `json:"has_links" doc:"filter:links."`
	HasMentions     bool     `json:"has_mentions" doc:"filter:mentions."`
	HasHashtags     bool     `json:"has_hashtags" doc:"filter:hashtags."`
	MinFaves        int      `json:"min_faves" doc:"min_faves:, at least 0."`
	MinLikes        int      `json:"min_likes" doc:"Alias of min_faves; it wins when both are set."`
	MinReplies      int      `json:"min_replies" doc:"min_replies:, at least 0."`
	MinRetweets     int      `json:"min_retweets" doc:"min_retweets:, at least 0."`
	Since           string   `json:"since" doc:"since:YYYY-MM-DD."`
	Until           string   `json:"until" doc:"until:YYYY-MM-DD."`
	Place           string   `json:"place" doc:"place: id."`
	Geocode         string   `json:"geocode" doc:"geocode: lat,long,radius."`
	Near            string   `json:"near" doc:"near: location (with within)."`
	Within          string   `json:"within" doc:"within: radius."`
	List            string   `json:"list" doc:"list: id (restrict to a list's members)."`
	QuotedTweetID   string   `json:"quoted_tweet_id" doc:"quoted_tweet_id: (tweets quoting this tweet)."`
	SinceID         string   `json:"since_id" doc:"since_id: (tweets after this tweet id)."`
	MaxID           string   `json:"max_id" doc:"max_id: (tweets up to this tweet id)."`
}

// tweetSearchBody is the JSON body of POST /v1/tweets/search.
type tweetSearchBody struct {
	searchFilterBody
	Product string `json:"product" doc:"Latest, Top, Media or Lists (default Latest)."`
}

// errNoSearchCriterion refuses a search with neither q nor a filter.
var errNoSearchCriterion = errors.New("provide q or at least one search filter (from, since, min_faves, ...)")

// query renders the body into x.com's rawQuery string. It refuses a negative
// minimum and a body with no criterion, so a search always has an operator.
func (b searchFilterBody) query() (string, error) {
	err := nonNegative(namedInt{"min_faves", b.MinFaves}, namedInt{"min_likes", b.MinLikes},
		namedInt{"min_replies", b.MinReplies}, namedInt{"min_retweets", b.MinRetweets})
	if err != nil {
		return "", err
	}
	built := xapi.BuildSearchQuery(b.filters())
	if built == "" {
		return "", errNoSearchCriterion
	}
	return built, nil
}

// filters maps the body onto xapi.SearchFilters.
func (b searchFilterBody) filters() xapi.SearchFilters {
	minLikes := b.MinLikes
	if minLikes == 0 {
		minLikes = b.MinFaves
	}
	return xapi.SearchFilters{
		Query:            b.Q,
		AllWords:         trimmed(b.AllWords),
		AnyWords:         trimmed(b.AnyWords),
		ExactPhrases:     trimmed(b.ExactPhrases),
		ExcludeWords:     trimmed(b.ExcludeWords),
		HashtagsAny:      trimmed(b.Hashtags),
		HashtagsExclude:  trimmed(b.ExcludeHashtags),
		FromUsers:        trimmed(b.From),
		ToUsers:          trimmed(b.To),
		MentioningUsers:  trimmed(b.Mention),
		Lang:             b.Lang,
		TweetType:        b.TweetType,
		VerifiedOnly:     b.Verified,
		BlueVerifiedOnly: b.BlueVerified,
		HasImages:        b.HasImages,
		HasVideos:        b.HasVideos,
		HasLinks:         b.HasLinks,
		HasMentions:      b.HasMentions,
		HasHashtags:      b.HasHashtags,
		MinLikes:         minLikes,
		MinReplies:       b.MinReplies,
		MinRetweets:      b.MinRetweets,
		Since:            b.Since,
		Until:            b.Until,
		Place:            b.Place,
		Geocode:          b.Geocode,
		Near:             b.Near,
		Within:           b.Within,
		List:             b.List,
		QuotedTweetID:    b.QuotedTweetID,
		SinceID:          b.SinceID,
		MaxID:            b.MaxID,
	}
}

// communityPostSearchBody is the JSON body of POST /v1/communities/tweets/search.
type communityPostSearchBody struct {
	Q       string `json:"q" doc:"Query (required), kept verbatim; x.com's search operators apply. A query with no search term (such as OR or -) is a 400."`
	Product string `json:"product" doc:"Top or Latest (default Latest)."`
}

// keywordBody is the JSON body of a search that takes one required keyword.
type keywordBody struct {
	Q string `json:"q" doc:"Keyword (required)."`
}

// keyword reads a keywordBody and answers 400 for a blank keyword, which x.com
// would answer with unrelated suggestions.
func keyword(w http.ResponseWriter, r *http.Request) (string, bool) {
	var b keywordBody
	if !readQuery(w, r, &b) {
		return "", false
	}
	q := strings.TrimSpace(b.Q)
	if q == "" {
		writeError(w, http.StatusBadRequest, "q is required")
		return "", false
	}
	return q, true
}

// maxLookup is the most ids or handles one lookup takes: x.com rejects larger
// batches, and the latest-tweets lookup makes one request per user.
const maxLookup = 100

// lookupBody is the JSON body of the user lookups.
type lookupBody struct {
	IDs     []string `json:"ids" doc:"Numeric user ids as strings, at most 100."`
	Handles []string `json:"handles" doc:"Handles (an @ is optional), at most 100."`
}

// tweetLookupBody is the JSON body of POST /v1/tweets/lookup.
type tweetLookupBody struct {
	IDs []string `json:"ids" doc:"Numeric tweet ids as strings (required), at most 100."`
}

// checkIDs refuses a list over maxLookup and an id x.com cannot parse: x.com
// fails a whole UsersByRestIds or TweetResultsByRestIds batch on one value that
// does not parse as int64, so the valid ids would come back empty.
func checkIDs(ids []string) error {
	if len(ids) > maxLookup {
		return fmt.Errorf("ids takes at most %d ids", maxLookup)
	}
	for _, id := range ids {
		if !validID(id) {
			return fmt.Errorf("ids must hold numeric ids; %q is not one", id)
		}
	}
	return nil
}

// eitherUsers reads a lookupBody that names users by ids or by handles, not
// both, and answers 400 otherwise.
func eitherUsers(w http.ResponseWriter, r *http.Request) (ids, handles []string, ok bool) {
	var b lookupBody
	if !readQuery(w, r, &b) {
		return nil, nil, false
	}
	ids, handles = trimmed(b.IDs), trimmed(b.Handles)
	var err error
	switch {
	case len(ids) == 0 && len(handles) == 0:
		err = errors.New("provide ids or handles")
	case len(ids) > 0 && len(handles) > 0:
		err = errors.New("provide ids or handles, not both")
	case len(handles) > maxLookup:
		err = fmt.Errorf("handles takes at most %d handles", maxLookup)
	default:
		err = checkIDs(ids)
	}
	if refuse(w, err) {
		return nil, nil, false
	}
	return ids, handles, true
}
