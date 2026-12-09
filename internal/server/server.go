package server

import (
	"log"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"x-rest-api/internal/httpcache"
	"x-rest-api/internal/openapi"
	"x-rest-api/internal/store"
	"x-rest-api/internal/version"
	"x-rest-api/internal/xapi"
)

// Server serves the /v1 REST API. The /admin panel is mounted as an external
// handler so both share one port.
type Server struct {
	store       *store.Store
	sess        *xapi.Session
	pool        *Pool
	spec        []byte // cached /v1 OpenAPI 3 document, built once in Routes
	refresh     func() (int, error)
	refreshing  atomic.Bool
	refreshedAt atomic.Int64 // UnixNano of the last successful automatic refresh; 0 before one
}

// queryIDRefreshGap is the least time between automatic queryId refreshes. An op
// whose queryId lives in a lazy chunk the refresh does not read keeps answering
// "Query not found", so without a gap every request to it would scan x.com again.
const queryIDRefreshGap = 15 * time.Minute

// NewServer builds the REST API server.
func NewServer(st *store.Store, sess *xapi.Session) *Server {
	return &Server{store: st, sess: sess, pool: NewPool(st)}
}

// SetRefresh wires the queryId refresh callback, triggered when x.com reports the
// GraphQL features are stale (error code 336) or does not know a queryId (404
// "Query not found").
func (s *Server) SetRefresh(fn func() (int, error)) { s.refresh = fn }

// triggerRefresh runs the queryId refresh once, skipping if one is in flight or a
// successful one ran less than queryIDRefreshGap ago, so a burst of stale replies
// does not stampede x.com. A failed refresh starts no gap. The admin panel's
// manual refresh calls the refresh function directly and is not limited.
func (s *Server) triggerRefresh() {
	if s.refresh == nil || s.refreshedRecently() || !s.refreshing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.refreshing.Store(false)
		n, err := s.refresh()
		if err != nil {
			log.Printf("queryid refresh (triggered by a stale queryId or features): %v", err)
			return
		}
		s.refreshedAt.Store(time.Now().UnixNano())
		log.Printf("queryid refresh (triggered by a stale queryId or features): %d ids", n)
	}()
}

// refreshedRecently reports whether a successful automatic refresh ran less than
// queryIDRefreshGap ago.
func (s *Server) refreshedRecently() bool {
	last := s.refreshedAt.Load()
	return last != 0 && time.Since(time.Unix(0, last)) < queryIDRefreshGap
}

// apiRoute is one /v1 operation: its OpenAPI metadata plus the chi handler. The
// same slice registers the routes and generates the OpenAPI document, so adding
// a route updates both the API and the docs from one place.
type apiRoute struct {
	openapi.Route
	Handler http.HandlerFunc
}

// cursorDoc documents ?cursor= on reads that page through pageThrough.
var cursorDoc = openapi.Param{Name: "cursor", In: "query", Type: "string", Desc: "Pagination cursor; when set, returns the next page that holds items. The response carries next_cursor, which is empty once the list ends."}

// countDoc documents ?count= on reads that page through pageThrough, which asks
// x.com for pageSize (100) items on every page.
// followRequestCursorDoc documents the integer cursor of the follow request lists.
var followRequestCursorDoc = openapi.Param{Name: "cursor", In: "query", Type: "string", Desc: "Pagination cursor: the next_cursor of the previous page, an integer. The response carries next_cursor, which is empty once the list ends."}

var countDoc = openapi.Param{Name: "count", In: "query", Type: "integer", Desc: "Items to read (default 40, max 200). Each page asks x.com for 100 items and comes back whole, so a reply can hold more than count (up to about 100 at a lower count); next_cursor continues after the last item returned."}

// rawPageCountDoc documents ?count= on raw routes that read one page: the
// value is the page size sent to x.com.
var rawPageCountDoc = openapi.Param{Name: "count", In: "query", Type: "integer", Desc: "Page size sent to x.com (default 40, at most 100); the reply is that one page."}

// rawListDoc documents ?raw= on paged reads: rawByVars returns x.com's reply
// as is, with no top-level next_cursor.
var rawListDoc = openapi.Param{Name: "raw", In: "query", Type: "boolean", Desc: "Return the unparsed GraphQL response instead of the flat model. The reply has no next_cursor; the next cursor is in x.com's reply: the Bottom cursor entry on timelines, slice_info.next_cursor on slice lists (community members, articles). A reply in which x.com reports an error and returns no data is answered with 403 (permission error) or 502."}

// rawCursorDoc documents ?cursor= on routes that always answer with x.com's
// raw reply.
var rawCursorDoc = openapi.Param{Name: "cursor", In: "query", Type: "string", Desc: "x.com's cursor from the previous reply: the Bottom cursor entry on timelines, slice_info.next_cursor on slice lists. The reply has no next_cursor. A reply in which x.com reports an error and returns no data is answered with 403 (permission error) or 502."}

// countParams documents the shared ?count=/?cursor=/?raw= queries on list endpoints.
var countParams = []openapi.Param{
	countDoc,
	cursorDoc,
	rawListDoc,
	{Name: "format", In: "query", Type: "string", Desc: "csv to return CSV instead of JSON (list results only; next cursor in X-Next-Cursor header)."},
}

// rawOnlyParams documents ?raw= on single-item (non-paginated) read endpoints.
var rawOnlyParams = []openapi.Param{
	{Name: "raw", In: "query", Type: "boolean", Desc: "Return the unparsed GraphQL response instead of the flat model."},
}

// synProfileParams documents GET /v1/users/{handle}/tweets/syndication: the
// page has no cursor and no GraphQL reply, so only ?format= applies.
var synProfileParams = []openapi.Param{
	{Name: "format", In: "query", Type: "string", Desc: "csv to return CSV instead of JSON."},
}

// analyticsParams documents the ?from/?to window and ?raw= on the account
// analytics overview. from/to accept RFC3339 or unix-ms.
var analyticsParams = []openapi.Param{
	{Name: "from", In: "query", Type: "string", Desc: "Start of the current window, RFC3339 or unix-ms (default 28 days before to)."},
	{Name: "to", In: "query", Type: "string", Desc: "End of the current window, RFC3339 or unix-ms (default now)."},
	{Name: "raw", In: "query", Type: "boolean", Desc: "Return the unparsed GraphQL response instead of the flat model."},
}

// rssParams documents the ?count= query on RSS feed endpoints (raw/csv/cursor do
// not apply; the feed is always the first page as RSS 2.0 XML).
var rssParams = []openapi.Param{
	{Name: "count", In: "query", Type: "integer", Desc: "Items to read for the feed (default 40, max 200). Each page asks x.com for 100 items and comes back whole, so a feed can hold more than count."},
}

// exploreParams documents GET /v1/explore: the parsed trends come from one
// call that takes no count or cursor; only raw=true pages.
var exploreParams = []openapi.Param{
	{Name: "count", In: "query", Type: "integer", Desc: "With raw=true only: page size sent to x.com (default 40, at most 100)."},
	{Name: "cursor", In: "query", Type: "string", Desc: "With raw=true only: x.com's cursor from the previous raw reply (its Bottom cursor entry)."},
	rawListDoc,
	{Name: "format", In: "query", Type: "string", Desc: "csv to return CSV instead of JSON."},
}

// aiTrendPostsParams documents GET /v1/trends/ai/{id}/posts: the tab picks
// the story's timeline, the rest pages as on other tweet lists.
var aiTrendPostsParams = []openapi.Param{
	{Name: "tab", In: "query", Type: "string", Desc: "top | latest (default top)."},
	countDoc,
	cursorDoc,
	rawListDoc,
	{Name: "format", In: "query", Type: "string", Desc: "csv to return CSV instead of JSON (next cursor in X-Next-Cursor header)."},
}

// storyParams documents GET /v1/trends/stories. x.com returns the topic's
// stories in one reply, with no cursor.
var storyParams = []openapi.Param{
	{Name: "topic", In: "query", Type: "string", Desc: "Topic name, case-sensitive (default \"Top Stories\", the topic of x.com's \"Today's News\" sidebar; \"For You\", \"News\" and \"Sports\" also return stories). x.com answers a name it does not know with an empty list."},
	{Name: "count", In: "query", Type: "integer", Desc: "Stories to return, 1 to 250 (default 40); any other value is a 400. There is no cursor: 250 is all x.com returns."},
	rawOnlyParams[0],
	{Name: "format", In: "query", Type: "string", Desc: "csv to return CSV instead of JSON."},
}

// sortParams documents the ?sort= reply ranking plus ?raw= on replies.
var sortParams = []openapi.Param{
	{Name: "sort", In: "query", Type: "string", Desc: "Reply ranking: relevance | recency | likes (default relevance)."},
	{Name: "raw", In: "query", Type: "boolean", Desc: "Return the unparsed GraphQL response instead of the flat model."},
}

// postsOnlyParams documents ?sort= on the posts-only route plus the list params.
var postsOnlyParams = append([]openapi.Param{
	{Name: "sort", In: "query", Type: "string", Desc: "popular for x.com's popular order, most-liked posts first (x.com ranks them; like counts are not strictly descending across pages); leave out for the newest first. Any other value is refused with 400."},
}, countParams...)

// idsParams documents the ?ids= query on batch-lookup endpoints.
var idsParams = []openapi.Param{
	{Name: "ids", In: "query", Type: "string", Required: true, Desc: "Comma-separated numeric ids (max 100)."},
	{Name: "raw", In: "query", Type: "boolean", Desc: "Return the unparsed GraphQL response instead of the flat model."},
}

// resolveParams documents the ?ids= / ?handles= query on the id<->username resolver.
var resolveParams = []openapi.Param{
	{Name: "ids", In: "query", Type: "string", Desc: "Comma-separated numeric ids to map to usernames (max 100)."},
	{Name: "handles", In: "query", Type: "string", Desc: "Comma-separated @handles to map to ids (max 100)."},
}

// usersByParams documents the batch profile lookup (?ids= or ?handles=).
var usersByParams = []openapi.Param{
	{Name: "ids", In: "query", Type: "string", Desc: "Comma-separated numeric ids (max 100)."},
	{Name: "handles", In: "query", Type: "string", Desc: "Comma-separated @handles (max 100)."},
	{Name: "raw", In: "query", Type: "boolean", Desc: "Return the unparsed GraphQL response (ids only)."},
}

// latestParams documents the bulk latest-tweet lookup (?ids= or ?handles=).
var latestParams = []openapi.Param{
	{Name: "ids", In: "query", Type: "string", Desc: "Comma-separated numeric ids (max 100)."},
	{Name: "handles", In: "query", Type: "string", Desc: "Comma-separated @handles (max 100)."},
}

// searchParams documents a search route that answers JSON: the filters, then
// ?count=, ?cursor=, ?raw= and ?format=.
func searchParams(withProduct bool) []openapi.Param {
	return append(searchFilters(withProduct), countParams...)
}

// searchFilters documents the structured-filter search query. q or any filter
// is enough; the filters render into x.com's rawQuery operator string.
// withProduct adds the tweets-only product selector.
func searchFilters(withProduct bool) []openapi.Param {
	p := []openapi.Param{
		{Name: "q", In: "query", Type: "string", Desc: "Raw query, kept verbatim; combined with the filters below. q or any one filter is required."},
	}
	if withProduct {
		p = append(p, openapi.Param{Name: "product", In: "query", Type: "string", Desc: "Latest | Top | Media | Lists (default Latest)."})
	}
	p = append(p,
		openapi.Param{Name: "all_words", In: "query", Type: "string", Desc: "Comma-separated; all must appear (AND)."},
		openapi.Param{Name: "any_words", In: "query", Type: "string", Desc: "Comma-separated; any may appear (OR)."},
		openapi.Param{Name: "exact_phrases", In: "query", Type: "string", Desc: "Comma-separated exact phrases (quoted)."},
		openapi.Param{Name: "exclude_words", In: "query", Type: "string", Desc: "Comma-separated words to exclude (-term)."},
		openapi.Param{Name: "hashtags", In: "query", Type: "string", Desc: "Comma-separated hashtags (OR); # optional."},
		openapi.Param{Name: "exclude_hashtags", In: "query", Type: "string", Desc: "Comma-separated hashtags to exclude."},
		openapi.Param{Name: "from", In: "query", Type: "string", Desc: "Comma-separated authors (from:)."},
		openapi.Param{Name: "to", In: "query", Type: "string", Desc: "Comma-separated reply targets (to:)."},
		openapi.Param{Name: "mention", In: "query", Type: "string", Desc: "Comma-separated mentioned users (@)."},
		openapi.Param{Name: "lang", In: "query", Type: "string", Desc: "Language code (lang:)."},
		openapi.Param{Name: "tweet_type", In: "query", Type: "string", Desc: "all|originals_only|replies_only|retweets_only|exclude_replies|exclude_retweets."},
		openapi.Param{Name: "verified", In: "query", Type: "boolean", Desc: "filter:verified."},
		openapi.Param{Name: "blue_verified", In: "query", Type: "boolean", Desc: "filter:blue_verified."},
		openapi.Param{Name: "has_images", In: "query", Type: "boolean", Desc: "filter:images."},
		openapi.Param{Name: "has_videos", In: "query", Type: "boolean", Desc: "filter:videos."},
		openapi.Param{Name: "has_links", In: "query", Type: "boolean", Desc: "filter:links."},
		openapi.Param{Name: "has_mentions", In: "query", Type: "boolean", Desc: "filter:mentions."},
		openapi.Param{Name: "has_hashtags", In: "query", Type: "boolean", Desc: "filter:hashtags."},
		openapi.Param{Name: "min_faves", In: "query", Type: "integer", Desc: "min_faves: (alias min_likes)."},
		openapi.Param{Name: "min_replies", In: "query", Type: "integer", Desc: "min_replies:."},
		openapi.Param{Name: "min_retweets", In: "query", Type: "integer", Desc: "min_retweets:."},
		openapi.Param{Name: "since", In: "query", Type: "string", Desc: "since:YYYY-MM-DD."},
		openapi.Param{Name: "until", In: "query", Type: "string", Desc: "until:YYYY-MM-DD."},
		openapi.Param{Name: "place", In: "query", Type: "string", Desc: "place: id."},
		openapi.Param{Name: "geocode", In: "query", Type: "string", Desc: "geocode: lat,long,radius."},
		openapi.Param{Name: "near", In: "query", Type: "string", Desc: "near: location (with within:)."},
		openapi.Param{Name: "within", In: "query", Type: "string", Desc: "within: radius."},
		openapi.Param{Name: "list", In: "query", Type: "string", Desc: "list: id (restrict to a list's members)."},
		openapi.Param{Name: "quoted_tweet_id", In: "query", Type: "string", Desc: "quoted_tweet_id: (tweets quoting this tweet)."},
		openapi.Param{Name: "since_id", In: "query", Type: "string", Desc: "since_id: (tweets after this tweet id)."},
		openapi.Param{Name: "max_id", In: "query", Type: "string", Desc: "max_id: (tweets up to this tweet id)."},
	)
	return p
}

// v1Routes is the single source of truth for the /v1 surface.
func (s *Server) v1Routes() []apiRoute {
	tweets := []xapi.Tweet{}
	writeOK := map[string]string{}
	route := func(m, p, sum string, resp any, params []openapi.Param) apiRoute {
		return apiRoute{
			Method: m, Path: p, Summary: sum, Tag: pathTag(p), Response: resp,
			Params: params, Secured: true,
		}
	}
	list := func(p, sum string, h http.HandlerFunc) apiRoute {
		r := route("GET", p, sum, tweets, countParams)
		r.Handler = h
		return r
	}

	rs := []apiRoute{
		with(route("GET", "/v1/users/{handle}", "Profile by handle or numeric id", xapi.XUser{}, rawOnlyParams), s.getUser),
		with(route("GET", "/v1/users/{handle}/id", "Resolve one handle or numeric id to {id, username}", xapi.UserIdentity{}, nil), s.userID),
		list("/v1/users/{handle}/tweets", "A user's posts", s.readTweets("handle", "UserTweets", (*xapi.XClient).UserTweets)),
		with(accountless(route("GET", "/v1/users/{handle}/tweets/syndication", "Up to about 100 of a user's posts that x.com picked for its embedded profile timeline, read with no account. Not the newest posts and not in date order; one page, no cursor; long posts are cut at about 280 characters with no mark. x.com allows 30 of these reads per 15 minutes from one IP. After x.com refuses, or after the last read of a window, the route answers 429 with Retry-After until x.com's reset time and does not ask x.com in that time.", tweets, synProfileParams)), s.syndicationProfile),
		list("/v1/users/{handle}/replies", "A user's posts and replies", s.readTweets("handle", "UserTweetsAndReplies", (*xapi.XClient).UserReplies)),
		list("/v1/users/{handle}/replies-only", "A user's replies only", s.readTweets("handle", "UserRepliesTimeline", (*xapi.XClient).UserRepliesOnly)),
		list("/v1/users/{handle}/reposts", "A user's reposts", s.readTweets("handle", "UserRepostsTimeline", (*xapi.XClient).UserReposts)),
		with(route("GET", "/v1/users/{handle}/posts-only", "A user's own posts without reposts, newest first or most-liked first", tweets, postsOnlyParams), s.userOriginals),
		list("/v1/users/{handle}/media", "A user's media posts", s.readTweets("handle", "UserMedia", (*xapi.XClient).UserMedia)),
		list("/v1/users/{handle}/highlights", "A user's highlights", s.readTweets("handle", "UserHighlightsTweets", (*xapi.XClient).UserHighlights)),
		list("/v1/users/{handle}/article-tweets", "A user's posts that carry long-form Articles (the profile's Articles tab), for any user", s.readTweets("handle", "UserArticlesTweets", (*xapi.XClient).UserArticleTweets)),
		list("/v1/users/{handle}/likes", "A user's liked posts", s.readTweets("handle", "Likes", (*xapi.XClient).Likes)),
		list("/v1/users/{handle}/mentions", "Tweets mentioning a user", s.userMentions),
		with(route("GET", "/v1/users/{handle}/articles", "Your own long-form Articles (account-scoped)", []xapi.Article{}, append([]openapi.Param{
			{Name: "lifecycle", In: "query", Type: "string", Desc: "Published (default) or Draft. Only the authenticated account's own Articles are returned, so pin your own account and pass your own handle."},
		}, countParams...)), s.userArticles),
		usersList("/v1/users/{handle}/followers", "A user's followers", s.readUsers("handle", "Followers", (*xapi.XClient).Followers)),
		usersList("/v1/users/{handle}/following", "Who a user follows", s.readUsers("handle", "Following", (*xapi.XClient).Following)),
		usersList("/v1/users/{handle}/verified-followers", "A user's verified followers", s.readUsers("handle", "BlueVerifiedFollowers", (*xapi.XClient).VerifiedFollowers)),
		usersList("/v1/users/{handle}/followers-you-know", "A user's followers that your account follows (account-scoped)", s.followersYouKnow),
		usersList("/v1/users/{handle}/subscriptions", "Creators a user subscribes to", s.readUsers("handle", "UserCreatorSubscriptions", (*xapi.XClient).Subscriptions)),
		usersList("/v1/users/{handle}/affiliates", "A user's business-profile affiliates", s.readUsers("handle", "UserBusinessProfileTeamTimeline", (*xapi.XClient).Affiliates)),
		with(route("GET", "/v1/users/{handle}/about", "Account origin, username history, identity verification", xapi.AccountAbout{}, rawOnlyParams), s.userAbout),
		with(route("GET", "/v1/users/{handle}/xchat", "Whether a user has set up XChat (how many XChat public keys the user has registered; no key material) and the user's chat permissions as x.com shows them to the account that serves the read, so they can differ between accounts; pin one with X-Account. No raw form, because x.com's reply carries the keys", xapi.XChatStatus{}, nil), s.userXChat),
		with(route("GET", "/v1/users/{handle}/translation", "Grok's translation of a user's profile description; 404 when the profile has no description", xapi.GrokTranslation{}, []openapi.Param{
			{Name: "lang", In: "query", Type: "string", Desc: "Target language (default: English): one of the 47 x.com web languages (de, ja, zh-cn, msa, fil, en-gb, ...); any other code is a 400."},
		}), s.userTranslation),
		with(route("GET", "/v1/users/{handle}/rss", "A user's posts as an RSS 2.0 feed", tweets, rssParams), s.rssTweets("handle", "UserTweets", (*xapi.XClient).UserTweets)),

		with(route("GET", "/v1/users/by", "Look up many profiles by numeric id or handle", []xapi.XUser{}, usersByParams), s.usersByIDs),
		with(route("GET", "/v1/users/resolve", "Bulk resolve ids to usernames or handles to ids ({id, username})", []xapi.UserIdentity{}, resolveParams), s.usersResolve),
		with(route("GET", "/v1/users/latest", "Most recent tweet of each user (by ids or handles)", tweets, latestParams), s.usersLatest),

		with(route("GET", "/v1/tweets/{id}", "Focal tweet with its reply thread; 404 when x.com withholds the tweet (the message is x.com's sentence, which follows the serving account's access)", xapi.TweetThread{}, rawOnlyParams), s.getTweet),
		with(route("GET", "/v1/tweets/{id}/result", "A single tweet without its thread", xapi.Tweet{}, rawOnlyParams), s.getTweetResult),
		with(route("GET", "/v1/tweets/{id}/thread", "The author's self-thread the tweet belongs to, root first; 404 like /v1/tweets/{id} when x.com does not serve the tweet", tweets, rawOnlyParams), s.tweetThread),
		with(route("GET", "/v1/tweets/{id}/replies", "Direct replies to a tweet; 404 like /v1/tweets/{id} when x.com does not serve the tweet", tweets, sortParams), s.tweetReplies),
		list("/v1/tweets/{id}/quotes", "Tweets quoting a tweet", s.tweetQuotes),
		list("/v1/tweets/{id}/hidden", "Hidden replies under a tweet", s.hiddenReplies),
		with(route("GET", "/v1/tweets/{id}/notes", "Community notes on a tweet, including proposals", xapi.CommunityNotes{}, rawOnlyParams), s.tweetNotes),
		with(accountless(route("GET", "/v1/tweets/{id}/oembed", "x.com's oEmbed embed HTML for a tweet, read with no account; 404 when x.com has no tweet to embed. x.com embeds the original tweet for a repost id.", xapi.OEmbed{}, oembedParams)), numericID("tweet", s.tweetOEmbed)),
		with(route("GET", "/v1/community-notes/timeline", "Tweets on the Community Notes home page: recent tweets with a note rated helpful", []xapi.Tweet{}, rawOnlyParams), s.notesTimeline),
		with(route("GET", "/v1/community-notes/public-data", "Download links of the latest Community Notes public data files (notes, ratings, status history, enrollment)", xapi.NotesPublicData{}, rawOnlyParams), s.notesPublicData),
		with(route("GET", "/v1/community-notes/contributors/{alias}", "A Community Notes contributor's profile and counts by alias (case-sensitive); 404 for an alias x.com has no contributor under", xapi.NoteContributor{}, rawOnlyParams), s.noteContributor),
		with(route("GET", "/v1/community-notes/contributors/{alias}/notes", "Notes a contributor wrote; empty for a contributor with no notes, 404 for an alias x.com has no contributor under", []xapi.CommunityNoteEntry{}, countParams), s.contributorNotes),
		with(route("GET", "/v1/community-notes/{id}", "One Community Note by id, with the tweet it is on; 404 for an id x.com has no note under", xapi.CommunityNoteEntry{}, rawOnlyParams), numericID("note", s.communityNote)),
		with(route("GET", "/v1/tweets/{id}/history", "A tweet's edit history (raw)", map[string]any{}, rawOnlyParams), s.tweetHistory),
		with(route("GET", "/v1/tweets/{id}/translation", "A tweet's machine translation, by the web client's Translate post (Google) or by Grok", xapi.Translation{}, []openapi.Param{
			{Name: "source", In: "query", Type: "string", Desc: "google (default) or grok. Grok sends no source_language and answers a deleted or protected tweet with x.com's own 500 error (code 131)."},
			{Name: "lang", In: "query", Type: "string", Desc: "Target language code (default: English). google: a code such as de or pt-br; a code x.com does not translate into is a 400. grok: one of the 47 x.com web languages (de, ja, zh-cn, msa, fil, en-gb, ...); any other code is a 400."},
		}), s.tweetTranslation),
		with(route("GET", "/v1/tweets/{id}/note-translation", "Grok's English translation of the community note the tweet shows; 404 when the tweet shows none", xapi.GrokTranslation{}, nil), s.tweetNoteTranslation),
		usersList("/v1/tweets/{id}/retweeters", "Users who reposted a tweet", s.getRetweeters),
		usersList("/v1/tweets/{id}/likers", "Users who liked a tweet", s.getLikers),
		with(route("GET", "/v1/tweets/by", "Look up many tweets by numeric id", tweets, idsParams), s.tweetsByIDs),

		with(route("GET", "/v1/search", "Keyword/filter search (tweets)", tweets, searchParams(true)), s.search),
		with(route("GET", "/v1/search/people", "Keyword/filter search (users)", []xapi.XUser{}, searchParams(false)), s.searchPeople),
		with(route("GET", "/v1/search/rss", "Search results as an RSS 2.0 feed", tweets, append(searchFilters(false), rssParams...)), s.searchRSS),
		with(route("GET", "/v1/search/community-posts", "Search the posts of every Community, as the Communities tab does", tweets, append([]openapi.Param{
			{Name: "q", In: "query", Type: "string", Desc: "Query (required), kept verbatim; x.com's search operators apply. A query with no search term (such as OR or -) is a 400."},
			{Name: "product", In: "query", Type: "string", Desc: "Top | Latest (default Latest)."},
		}, countParams...)), s.searchCommunityPosts),
		with(route("GET", "/v1/lists/by-slug", "List metadata by owner handle + slug", xapi.List{}, []openapi.Param{
			{Name: "owner", In: "query", Type: "string", Desc: "List owner's @handle."},
			{Name: "slug", In: "query", Type: "string", Desc: "List slug."},
		}), s.listBySlug),
		with(route("GET", "/v1/lists/{id}", "List metadata", xapi.List{}, rawOnlyParams), numericID("list", s.listInfo)),
		list("/v1/lists/{id}/tweets", "List timeline", numericID("list", s.listTweets)),
		with(route("GET", "/v1/lists/{id}/rss", "List timeline as an RSS 2.0 feed", tweets, rssParams), numericID("list", s.rssTweets("id", "ListLatestTweetsTimeline", (*xapi.XClient).ListTweets))),
		usersList("/v1/lists/{id}/members", "List members", numericID("list", s.readUsersID("id", "ListMembers", "listId", (*xapi.XClient).ListMembers))),
		usersList("/v1/lists/{id}/subscribers", "List subscribers", numericID("list", s.readUsersID("id", "ListSubscribers", "listId", (*xapi.XClient).ListSubscribers))),
		with(route("GET", "/v1/users/{handle}/lists", "Lists a user owns", []xapi.List{}, countParams), s.userLists),
		with(route("GET", "/v1/users/{handle}/lists/memberships", "Lists a user is a member of (a page holds about 20 lists; is_member does not describe this user)", []xapi.List{}, countParams), s.userListMemberships),
		writeRoute(route("POST", "/v1/lists", "Create a list", map[string]any{}, nil), createListBody{}, 201, s.createList),
		writeRoute(route("PATCH", "/v1/lists/{id}", "Update a list's name/description/visibility", writeOK, nil), updateListBody{}, 200, numericID("list", s.updateList)),
		writeRoute(route("DELETE", "/v1/lists/{id}", "Delete a list", writeOK, nil), nil, 200, numericID("list", s.deleteList)),
		writeRoute(route("POST", "/v1/lists/{id}/members", "Add a member to a list", writeOK, nil), listMemberBody{}, 200, numericID("list", s.listAddMember)),
		writeRoute(route("DELETE", "/v1/lists/{id}/members/{userId}", "Remove a member from a list", writeOK, nil), nil, 200, numericID("list", s.listRemoveMember)),
		writeRoute(route("POST", "/v1/lists/{id}/mute", "Mute a list", writeOK, nil), nil, 200, numericID("list", s.muteList)),
		writeRoute(route("DELETE", "/v1/lists/{id}/mute", "Unmute a list", writeOK, nil), nil, 200, numericID("list", s.unmuteList)),
		writeRoute(route("POST", "/v1/communities/{id}/join", "Join an open community", writeOK, nil), nil, 200, numericID("community", s.joinCommunity)),
		writeRoute(route("DELETE", "/v1/communities/{id}/join", "Leave a community", writeOK, nil), nil, 200, numericID("community", s.leaveCommunity)),
		writeRoute(route("POST", "/v1/lists/{id}/subscribe", "Subscribe to a list", writeOK, nil), nil, 200, numericID("list", s.subscribeList)),
		writeRoute(route("DELETE", "/v1/lists/{id}/subscribe", "Unsubscribe from a list", writeOK, nil), nil, 200, numericID("list", s.unsubscribeList)),
		with(route("GET", "/v1/communities/search", "Search communities by keyword (raw)", map[string]any{}, []openapi.Param{
			{Name: "q", In: "query", Type: "string", Desc: "Keyword (required)."},
			{Name: "cursor", In: "query", Type: "string", Desc: "Pagination cursor: the next_cursor of the previous page."},
		}), s.searchCommunities),
		list("/v1/communities/{id}/tweets", "Community timeline", numericID("community", s.communityTweets)),
		list("/v1/communities/{id}/media", "Community media-only timeline", numericID("community", s.communityMedia)),
		list("/v1/communities/{id}/hashtag/{tag}", "Community timeline filtered to one hashtag", numericID("community", s.communityHashtag)),
		usersList("/v1/communities/{id}/members", "Community members", numericID("community", s.readUsersID("id", "membersSliceTimeline_Query", "communityId", (*xapi.XClient).CommunityMembers))),
		usersList("/v1/communities/{id}/moderators", "Community moderators", numericID("community", s.readUsersID("id", "moderatorsSliceTimeline_Query", "communityId", (*xapi.XClient).CommunityModerators))),
		with(route("GET", "/v1/communities/{id}", "Community details: counts, join and invite policies, rules, banner, creator, admin and a members preview; role is the answering account's role (pin it with X-Account). 404 for an id x.com has no Community for", xapi.Community{}, rawOnlyParams), numericID("community", s.communityInfo)),
		with(route("GET", "/v1/trends", "Trends by category (raw)", map[string]any{}, []openapi.Param{
			{Name: "category", In: "query", Type: "string", Desc: "trending | news | sport | entertainment, or a literal timeline id (default trending)."},
			rawPageCountDoc,
			rawCursorDoc,
		}), s.trends),
		with(route("GET", "/v1/trends/sidebar", "Personalized \"What's happening\" trends (ExploreSidebar)", []xapi.Trend{}, rawOnlyParams), s.sidebarTrends),
		with(route("GET", "/v1/trends/place/{woeid}", "Trends of one place by its WOEID (REST 1.1 trends/place): about 50 trends, each with its decoded search query and x.com's post count (null when x.com gives none); 1 is worldwide, /v1/trends/locations lists the others. 404 for a WOEID x.com has no trends for", xapi.PlaceTrends{}, placeTrendParams), s.placeTrends),
		with(route("GET", "/v1/trends/locations", "Every place x.com keeps trends for, with its WOEID (REST 1.1 trends/available), in one reply", []xapi.TrendLocation{}, nil), s.trendLocations),
		with(route("GET", "/v1/trends/locations/closest", "The place x.com keeps trends for that is closest to the coordinates (REST 1.1 trends/closest)", []xapi.TrendLocation{}, closestParams), s.closestTrendLocations),
		with(route("GET", "/v1/explore", "Explore \"For You\" trends, incl. AI news stories (ExplorePage); an AI story carries trend_id", []xapi.Trend{}, exploreParams), s.explore),
		with(route("GET", "/v1/trends/ai/{id}", "AI \"Today's News\" story: x.com's AI-written title and summary, topics, last update and its Top and Latest post timeline ids; {id} is a trend_id from /v1/explore or /v1/trends/stories. 404 for an id x.com has no story for", xapi.AITrend{}, rawOnlyParams), numericID("trend", s.aiTrend)),
		with(route("GET", "/v1/trends/ai/{id}/posts", "Posts of an AI \"Today's News\" story, from its Top or Latest timeline; 404 for an id x.com has no story for", tweets, aiTrendPostsParams), numericID("trend", s.aiTrendPosts)),
		with(route("GET", "/v1/trends/stories", "Stories of a \"Today's News\" topic (useStoryTopicQuery); each trend_id opens the story at /v1/trends/ai/{id}", []xapi.AIStory{}, storyParams), s.aiStories),
		with(route("GET", "/v1/topics/{id}", "Topic name, description and icon by numeric id; following and not_interested are the answering account's state (pin it with X-Account)", xapi.Topic{}, rawOnlyParams), s.topicInfo),
		with(route("GET", "/v1/analytics/overview", "Your account analytics overview (account-scoped)", xapi.AccountAnalytics{}, analyticsParams), s.accountAnalytics),
		with(route("GET", "/v1/notifications", "Notifications timeline (raw, account-scoped)", map[string]any{}, []openapi.Param{
			rawPageCountDoc,
			rawCursorDoc,
		}), s.notifications),
		with(route("GET", "/v1/spaces/live", "Live Spaces from your network (account-scoped)", []xapi.LiveSpace{}, nil), s.liveSpaces),
		with(route("GET", "/v1/spaces/{id}", "Space info by id", xapi.Space{}, rawOnlyParams), s.spaceInfo),
		with(route("GET", "/v1/spaces/{id}/stream", "A Space's live stream status", xapi.LiveStreamStatus{}, nil), s.spaceStream),
		with(route("GET", "/v1/broadcasts/{id}", "Live video Broadcast by id", xapi.Broadcast{}, rawOnlyParams), s.broadcastInfo),
		with(route("GET", "/v1/broadcasts/{id}/stream", "A Broadcast's live stream status", xapi.LiveStreamStatus{}, nil), s.broadcastStream),
		with(route("GET", "/v1/hashflags", "Active hashflag emojis (hashmojis)", []xapi.Hashflag{}, nil), s.hashflags),
		with(route("GET", "/v1/jobs/search", "Search X Jobs", []xapi.Job{}, []openapi.Param{
			{Name: "keyword", In: "query", Type: "string", Desc: "Search keyword."},
			{Name: "location", In: "query", Type: "string", Desc: "Location name."},
			{Name: "location_id", In: "query", Type: "string", Desc: "Location id (from /v1/jobs/locations)."},
			{Name: "location_type", In: "query", Type: "string", Desc: "e.g. REMOTE."},
			{Name: "seniority", In: "query", Type: "string", Desc: "Seniority level."},
			{Name: "company", In: "query", Type: "string", Desc: "Company name."},
			{Name: "employment_type", In: "query", Type: "string", Desc: "e.g. FULL_TIME."},
			{Name: "industry", In: "query", Type: "string", Desc: "Industry."},
			{Name: "count", In: "query", Type: "integer", Desc: "Items to return (default 25)."},
			{Name: "cursor", In: "query", Type: "string", Desc: "Pagination cursor: the next_cursor of the previous page."},
		}), s.jobSearch),
		with(route("GET", "/v1/jobs/locations", "Job location suggestions", []xapi.JobLocation{}, []openapi.Param{
			{Name: "query", In: "query", Type: "string", Desc: "Location query."},
		}), s.jobLocations),
		with(route("GET", "/v1/jobs/{id}", "Job details by id", xapi.Job{}, nil), s.jobDetails),
		with(route("GET", "/v1/dm/inbox", "Direct message inbox (account-scoped)", xapi.Inbox{}, []openapi.Param{
			{Name: "cursor", In: "query", Type: "string", Desc: "Inbox pagination cursor (min_entry_id from a previous page)."},
		}), s.dmInbox),
		with(route("GET", "/v1/dm/conversations/{id}", "A DM conversation (account-scoped)", xapi.Conversation{}, []openapi.Param{
			{Name: "cursor", In: "query", Type: "string", Desc: "Load older history (oldest message id from a previous page)."},
		}), s.dmConversation),
		writeRoute(route("DELETE", "/v1/dm/conversations/{id}", "Delete (leave) a DM conversation", writeOK, nil), nil, 200, s.deleteConversation),
		writeRoute(route("POST", "/v1/dm/conversations/{id}/messages", "Send a direct message", xapi.DirectMessage{}, nil), sendDMBody{}, 201, s.sendDM),
		writeRoute(route("POST", "/v1/dm/users/{id}/messages", "Send a direct message to a user by numeric id; x.com opens the conversation when there is none. The account first asks x.com whether the user takes its messages: 403 when not (nothing is sent), 404 for an id with no account", xapi.DirectMessage{}, nil), sendDMBody{}, 201, numericID("user", s.sendUserDM)),
		with(route("GET", "/v1/bookmarks/folders", "Bookmark folders (raw, account-scoped)", map[string]any{}, []openapi.Param{
			rawCursorDoc,
		}), s.bookmarkFolders),
		list("/v1/bookmarks/folders/{id}", "Tweets in a bookmark folder (account-scoped)", numericID("bookmark folder", s.bookmarkFolderTweets)),
		writeRoute(route("POST", "/v1/bookmarks/folders", "Create a bookmark folder (X Premium; 403 for an account without folders). name is trimmed, at most 25 UTF-16 code units and not blank", xapi.BookmarkFolder{}, nil), folderNameBody{}, 201, s.createBookmarkFolder),
		writeRoute(route("PATCH", "/v1/bookmarks/folders/{id}", "Rename a bookmark folder; name follows the rules of POST /v1/bookmarks/folders", xapi.BookmarkFolder{}, nil), folderNameBody{}, 200, numericID("bookmark folder", s.editBookmarkFolder)),
		writeRoute(route("DELETE", "/v1/bookmarks/folders/{id}", "Delete a bookmark folder; its tweets stay bookmarked", writeOK, nil), nil, 200, numericID("bookmark folder", s.deleteBookmarkFolder)),
		writeRoute(route("POST", "/v1/bookmarks/folders/{id}/tweets/{tweetId}", "Put a tweet in a bookmark folder", writeOK, nil), nil, 200, numericID("bookmark folder", s.addTweetToBookmarkFolder)),
		writeRoute(route("DELETE", "/v1/bookmarks/folders/{id}/tweets/{tweetId}", "Take a tweet out of a bookmark folder", writeOK, nil), nil, 200, numericID("bookmark folder", s.removeTweetFromBookmarkFolder)),
		list("/v1/bookmarks", "Bookmarks (account-scoped)", s.bookmarks),
		with(route("GET", "/v1/home", "Home feed (account-scoped)", tweets, []openapi.Param{
			countDoc,
			{Name: "chronological", In: "query", Type: "boolean", Desc: "true for the Following (latest) feed."},
			{Name: "latest", In: "query", Type: "boolean", Desc: "Alias of chronological."},
			cursorDoc,
			rawListDoc,
		}), s.home),
		with(route("GET", "/v1/suggestions", "Who-to-follow recommendations (account-scoped)", []xapi.XUser{}, []openapi.Param{
			{Name: "creator_only", In: "query", Type: "boolean", Desc: "Limit to creators."},
			countDoc,
			cursorDoc,
		}), s.suggestions),
		with(route("GET", "/v1/blocks", "Blocked accounts (account-scoped)", []xapi.XUser{}, []openapi.Param{
			countDoc,
			cursorDoc,
		}), s.blockedAccounts),
		with(route("GET", "/v1/mutes", "Muted accounts (account-scoped)", []xapi.XUser{}, []openapi.Param{
			countDoc,
			cursorDoc,
		}), s.mutedAccounts),
		with(route("GET", "/v1/follow-requests/incoming", "Users waiting for the account to accept their follow request, which a protected account receives (account-scoped). One page of up to 100 users per call", []xapi.XUser{}, []openapi.Param{
			followRequestCursorDoc,
		}), s.followRequests(xapi.FollowRequestsIncoming)),
		with(route("GET", "/v1/follow-requests/outgoing", "Protected users the account asked to follow and that have not answered (account-scoped). One page of up to 100 users per call", []xapi.XUser{}, []openapi.Param{
			followRequestCursorDoc,
		}), s.followRequests(xapi.FollowRequestsOutgoing)),
		with(route("GET", "/v1/account/me", "Your own profile (account-scoped)", xapi.XUser{}, rawOnlyParams), s.accountMe),
		with(route("GET", "/v1/lists", "Your own lists (account-scoped)", []xapi.List{}, []openapi.Param{
			countDoc,
			cursorDoc,
		}), s.ownLists),
		with(route("GET", "/v1/analytics", "Account analytics overview (account-scoped)", map[string]any{}, []openapi.Param{
			{Name: "from_time", In: "query", Type: "string", Desc: "Window start (ISO or epoch)."},
			{Name: "to_time", In: "query", Type: "string", Desc: "Window end (ISO or epoch)."},
			{Name: "granularity", In: "query", Type: "string", Desc: "Daily | Weekly (default Daily)."},
			{Name: "metrics", In: "query", Type: "string", Desc: "Comma-separated metric names: Engagements, Impressions, ProfileVisits, Follows, Replies, Likes, Retweets, Bookmark, Share, UrlClicks, CreateTweet, CreateQuote, CreateReply, Unfollows (default all)."},
			{Name: "verified_followers", In: "query", Type: "boolean", Desc: "Include verified-follower breakdown."},
		}), s.analytics),

		writeRoute(route("POST", "/v1/media", "Upload media (multipart field 'file'); returns media_id. An optional field 'alt_text' sets the alt text, under the rules of POST /v1/media/{id}/alt-text", map[string]any{}, nil), nil, 201, s.uploadMedia),
		writeRoute(route("POST", "/v1/media/{id}/alt-text", "Set the alt text of media the account uploaded, before a tweet attaches it: after that x.com answers 200 but the tweet keeps its alt text. text is at most 1000 UTF-16 code units (a character outside the Basic Multilingual Plane, such as most emoji, counts as 2) and must not be blank", map[string]any{}, nil), altTextBody{}, 200, numericID("media", s.setAltText)),
		writeRoute(route("POST", "/v1/tweets", "Post a tweet, reply, or quote (optional media_ids). tagged_users tags up to 10 users, by id, in every attached photo or video; x.com drops a user who does not allow tags, so the reply's media tags list the users x.com kept. reply_settings limits who can reply: everyone (the default), following, mentionedUsers, verified, subscribers or MyNetwork. poll attaches a text poll: 2 to 4 non-blank choices of at most 25 characters and duration_minutes from 5 to 10080 (default 1440); a poll needs text and cannot go with media_ids or quote_of, and the reply's card holds the poll. community_id posts the tweet in a community the account belongs to (403 when it does not, 404 for a community x.com does not know) and cannot go with reply_settings; broadcast, which needs community_id, also shows it to the account's followers", xapi.Tweet{}, nil), createTweetBody{}, 201, s.createTweet),
		writeRoute(route("POST", "/v1/notes", "Post a long-form (note) tweet or reply (requires X Premium)", xapi.Tweet{}, nil), createNoteBody{}, 201, s.createNote),
		writeRoute(route("POST", "/v1/community-notes", "Write a Community Note on a tweet; 403 when x.com refuses the account the write (a BirdwatchError, such as NoVerifiedPhoneNumber). tags take the classification's reasons; text is at most 280 characters, a link counting as one", map[string]any{}, nil), xapi.NoteInput{}, 201, s.createCommunityNote),
		writeRoute(route("DELETE", "/v1/community-notes/{id}", "Delete a Community Note the account wrote", writeOK, nil), nil, 200, numericID("note", s.deleteCommunityNote)),
		writeRoute(route("POST", "/v1/community-notes/{id}/rating", "Rate a Community Note; 403 when x.com refuses the account the write", map[string]any{}, nil), xapi.RatingInput{}, 200, numericID("note", s.rateCommunityNote)),
		writeRoute(route("DELETE", "/v1/community-notes/{id}/rating", "Delete the account's rating of a Community Note", writeOK, nil), nil, 200, numericID("note", s.deleteCommunityNoteRating)),
		writeRoute(route("DELETE", "/v1/tweets/{id}", "Delete a tweet", writeOK, nil), nil, 200, numericID("tweet", s.deleteTweet)),
		writeRoute(route("POST", "/v1/tweets/{id}/like", "Like a tweet", writeOK, nil), nil, 200, numericID("tweet", s.likeTweet)),
		writeRoute(route("POST", "/v1/tweets/{id}/unlike", "Remove a like", writeOK, nil), nil, 200, numericID("tweet", s.unlikeTweet)),
		writeRoute(route("POST", "/v1/tweets/{id}/vote", "Vote in a tweet's poll (choice is the 1-based option number)", xapi.Poll{}, nil), pollVoteBody{}, 200, s.voteTweet),
		writeRoute(route("POST", "/v1/tweets/{id}/retweet", "Repost a tweet", writeOK, nil), nil, 201, numericID("tweet", s.retweet)),
		writeRoute(route("DELETE", "/v1/tweets/{id}/retweet", "Remove a repost", writeOK, nil), nil, 200, numericID("tweet", s.unretweet)),
		writeRoute(route("POST", "/v1/tweets/{id}/bookmark", "Bookmark a tweet", writeOK, nil), nil, 200, numericID("tweet", s.createBookmark)),
		writeRoute(route("DELETE", "/v1/tweets/{id}/bookmark", "Remove a bookmark", writeOK, nil), nil, 200, numericID("tweet", s.deleteBookmark)),
		writeRoute(route("POST", "/v1/tweets/{id}/pin", "Pin one of your tweets to your profile", writeOK, nil), nil, 200, numericID("tweet", s.pinTweet)),
		writeRoute(route("DELETE", "/v1/tweets/{id}/pin", "Unpin a tweet from your profile", writeOK, nil), nil, 200, numericID("tweet", s.unpinTweet)),
		writeRoute(route("PUT", "/v1/tweets/{id}/reply-settings", "Change who can reply to one of your tweets: everyone, following, mentionedUsers, verified, subscribers or MyNetwork, the reply_settings values the tweet reads show. Another account's tweet is 403", writeOK, nil), replySettingsBody{}, 200, numericID("tweet", s.setReplySettings)),
		writeRoute(route("POST", "/v1/tweets/{id}/hide", "Hide a reply", writeOK, nil), nil, 200, numericID("tweet", s.hideReply)),
		writeRoute(route("DELETE", "/v1/tweets/{id}/hide", "Unhide a reply", writeOK, nil), nil, 200, numericID("tweet", s.unhideReply)),
		writeRoute(route("POST", "/v1/users/{handle}/follow", "Follow a user", writeOK, nil), nil, 200, s.followUser),
		writeRoute(route("DELETE", "/v1/users/{handle}/follow", "Unfollow a user", writeOK, nil), nil, 200, s.unfollowUser),
		writeRoute(route("DELETE", "/v1/users/{handle}/follower", "Remove a follower", writeOK, nil), nil, 200, s.removeFollower),
		writeRoute(route("POST", "/v1/users/{handle}/follow-request/accept", "Accept a user's request to follow the account; 409 when the user has no pending request", writeOK, nil), nil, 200, s.acceptFollowRequest),
		writeRoute(route("POST", "/v1/users/{handle}/follow-request/deny", "Deny a user's request to follow the account; 409 when the user has no pending request", writeOK, nil), nil, 200, s.denyFollowRequest),
		writeRoute(route("DELETE", "/v1/users/{handle}/follow-request", "Cancel the account's own pending request to follow a protected user; 409 when there is none", writeOK, nil), nil, 200, s.cancelFollowRequest),
		writeRoute(route("POST", "/v1/users/{handle}/mute", "Mute a user", writeOK, nil), nil, 200, s.muteUser),
		writeRoute(route("DELETE", "/v1/users/{handle}/mute", "Unmute a user", writeOK, nil), nil, 200, s.unmuteUser),
		writeRoute(route("POST", "/v1/users/{handle}/block", "Block a user", writeOK, nil), nil, 200, s.blockUser),
		writeRoute(route("DELETE", "/v1/users/{handle}/block", "Unblock a user", writeOK, nil), nil, 200, s.unblockUser),
		writeRoute(route("POST", "/v1/account/username", "Change your @username", writeOK, nil), usernameBody{}, 200, s.changeUsername),
		writeRoute(route("PATCH", "/v1/account/profile", "Update your profile (name/url/location/description)", writeOK, nil), updateProfileBody{}, 200, s.updateProfile),
		writeRoute(route("PUT", "/v1/account/profile/image", "Set your avatar from base64", writeOK, nil), imageBody{}, 200, s.updateProfileImage),
		writeRoute(route("PUT", "/v1/account/profile/banner", "Set your banner from base64", writeOK, nil), bannerBody{}, 200, s.updateProfileBanner),
		writeRoute(route("POST", "/v1/account/password", "Change your password (may rotate the session)", writeOK, nil), passwordBody{}, 200, s.changePassword),
		with(route("GET", "/v1/scheduled", "Your scheduled (unsent) tweets (raw, account-scoped)", map[string]any{}, nil), s.getScheduled),
		with(route("GET", "/v1/drafts", "Your saved draft tweets (raw, account-scoped)", map[string]any{}, nil), s.getDrafts),
		writeRoute(route("POST", "/v1/drafts", "Save a draft tweet", map[string]string{}, nil), draftBody{}, 201, s.createDraft),
		writeRoute(route("PATCH", "/v1/drafts/{id}", "Replace the text of a saved draft; text must not be blank", writeOK, nil), draftBody{}, 200, numericID("draft", s.editDraft)),
		writeRoute(route("DELETE", "/v1/drafts/{id}", "Delete a draft tweet", writeOK, nil), nil, 200, numericID("draft", s.deleteDraft)),
		writeRoute(route("POST", "/v1/scheduled", "Schedule a tweet for a future time; text must not be blank and execute_at (unix seconds) must be in the future", map[string]any{}, nil), scheduleTweetBody{}, 201, s.scheduleTweet),
		writeRoute(route("PATCH", "/v1/scheduled/{id}", "Replace the text and send time of a scheduled tweet; text and a future execute_at (unix seconds) are both required, because x.com replaces the whole scheduled tweet", writeOK, nil), scheduleTweetBody{}, 200, numericID("scheduled tweet", s.editScheduled)),
		writeRoute(route("DELETE", "/v1/scheduled/{id}", "Cancel a scheduled tweet", writeOK, nil), nil, 200, numericID("scheduled tweet", s.deleteScheduled)),
		writeRoute(route("POST", "/v1/grok/chat", "Chat with Grok (account-scoped)", xapi.GrokChatResponse{}, nil), grokChatBody{}, 200, s.grokChat),
		with(route("GET", "/v1/calls", "The account's X Calls calendar between from and to (account-scoped): events with one occurrence per repeat; times are unix seconds. x.com adds its holiday calendar as a HolidayEvent", []xapi.CalendarEvent{}, callWindowParams), s.getCalls),
		with(route("GET", "/v1/users/{handle}/calls", "The busy times a user's X Calls calendar shows the account (account-scoped): only times, all_day, status and kind, no titles", []xapi.CalendarEvent{}, callWindowParams), s.userCalls),
		with(route("GET", "/v1/calls/people", "Search the accounts the X Calls app offers to invite (account-scoped)", []xapi.CallUser{}, callPeopleParams), s.callPeople),
		with(route("GET", "/v1/calls/calendars", "Google and Outlook calendars linked to the account's X Calls calendar (account-scoped)", []xapi.CalendarLink{}, rawOnlyParams), s.calendarLinks),
		writeRoute(route("POST", "/v1/calls", "Schedule an X Calls event: start (unix seconds, a multiple of 60) and tz are required, duration_minutes defaults to 60, rrule repeats it; returns the event id and meeting link", xapi.ScheduledCall{}, nil), callCreateBody{}, 201, s.createCall),
		writeRoute(route("PATCH", "/v1/calls/{id}", "Change an X Calls event: scope (THIS, THIS_AND_FOLLOWING or ALL) is required and occurrence_start (from a calendar read) too unless scope is ALL; fields left out stay, tz goes only with start, rrule \"\" stops a repeat, attendee_user_ids [] leaves only the account invited, as the X Calls app does", writeOK, nil), callUpdateBody{}, 200, numericID("call", s.updateCall)),
		writeRoute(route("DELETE", "/v1/calls/{id}", "Cancel X Calls event occurrences named by scope and occurrence_start", writeOK, callCancelParams), nil, 200, numericID("call", s.cancelCall)),
		writeRoute(route("POST", "/v1/calls/{id}/rsvp", "Answer an X Calls invitation with ACCEPTED, DECLINED or TENTATIVE", writeOK, nil), callRSVPBody{}, 200, numericID("call", s.rsvpCall)),
		writeRoute(route("PUT", "/v1/calls/{id}/reminder", "Set the account's reminder on X Calls event occurrences, 0 to 10080 minutes before the start", writeOK, nil), callReminderBody{}, 200, numericID("call", s.setCallReminder)),
		writeRoute(route("PUT", "/v1/calls/{id}/metadata", "Replace the account's own color and hidden flag on X Calls event occurrences; an empty color and hidden false clear both", writeOK, nil), callMetadataBody{}, 200, numericID("call", s.setCallMetadata)),
		writeRoute(route("POST", "/v1/calls/external/rsvp", "Answer an event of a linked Google or Outlook calendar by the provider and external_id a calendar read shows", writeOK, nil), externalRSVPBody{}, 200, s.rsvpExternalCall),
		writeRoute(route("POST", "/v1/calls/calendars/refresh", "Ask x.com to read the linked Google and Outlook calendars again", writeOK, nil), nil, 200, s.refreshCalendars),
		writeRoute(route("DELETE", "/v1/calls/calendars/{provider}", "Remove the linked google or outlook calendar", writeOK, nil), nil, 200, s.unlinkCalendar),
	}
	return rs
}

// with attaches a handler to a route.
func with(r apiRoute, h http.HandlerFunc) apiRoute {
	r.Handler = h
	return r
}

// accountless marks a route whose handler reads with no x.com account, so its
// document leaves out the X-Account header.
func accountless(r apiRoute) apiRoute {
	r.Accountless = true
	return r
}

// usersList builds a GET route whose response is a user list with ?count=.
func usersList(p, sum string, h http.HandlerFunc) apiRoute {
	return apiRoute{
		Method: "GET", Path: p, Summary: sum, Tag: pathTag(p), Response: []xapi.XUser{},
		Params: countParams, Secured: true, Handler: h,
	}
}

// tagNames gives a readable group name to path segments that capitalizing
// alone leaves unclear.
var tagNames = map[string]string{
	"dm": "Direct messages",
}

// pathTag groups an operation by the first path segment after the API prefix
// (/v1/users/{handle} becomes "Users"), so the OpenAPI document lists one
// section per resource instead of every operation under one tag.
func pathTag(p string) string {
	parts := strings.SplitN(strings.TrimPrefix(p, "/"), "/", 3)
	if len(parts) < 2 || parts[1] == "" {
		return "General"
	}
	if name, ok := tagNames[parts[1]]; ok {
		return name
	}
	return strings.ToUpper(parts[1][:1]) + parts[1][1:]
}

// writeRoute sets a write route's request body and success status.
func writeRoute(r apiRoute, body any, status int, h http.HandlerFunc) apiRoute {
	r.RequestBody = body
	r.Status = status
	r.Handler = h
	return r
}

// Routes builds the root handler: /health, /openapi.json and /docs open, /v1
// behind the API key with request logging, and the admin panel mounted at /admin.
// It fails when an OpenAPI document cannot be built, so the server never starts
// serving an empty spec.
func (s *Server) Routes(admin http.Handler) (http.Handler, error) {
	routes := s.v1Routes()
	if err := s.buildSpec(routes); err != nil {
		return nil, err
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID, middleware.Logger, middleware.Recoverer)

	// Register GET and HEAD together: chi answers an unregistered HEAD with 405,
	// which breaks a monitor or a proxy that probes with HEAD.
	get := func(pattern string, h http.Handler) {
		r.Method(http.MethodGet, pattern, h)
		r.Method(http.MethodHead, pattern, h)
	}
	get("/health", noStore(http.HandlerFunc(s.health)))
	get("/openapi.json", httpcache.Bytes(s.spec, jsonContentType, httpcache.ShortLived))
	get("/docs", httpcache.Bytes(docsShell(), "text/html; charset=utf-8", httpcache.ShortLived))
	// The icon sits at the root, so the panel, the docs and a bare tab request
	// all resolve the same file.
	get("/favicon.svg", httpcache.Bytes(faviconSVG, "image/svg+xml", httpcache.Asset))
	r.Handle("/docs-static/*", http.StripPrefix("/docs-static/", docsStatic()))
	// The target depends on the session, so the redirect must not be cached.
	get("/", noStore(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin", http.StatusFound)
	})))

	r.Mount("/admin", admin)

	r.Route("/v1", func(v chi.Router) {
		v.Use(noStore)
		v.Use(s.requestLog)
		v.Use(s.apiKeyAuth)
		for _, rt := range routes {
			v.Method(rt.Method, strings.TrimPrefix(rt.Path, "/v1"), rt.Handler)
		}
	})
	return r, nil
}

// noStore marks a response uncacheable. Every /v1 response is live
// upstream data served under a Bearer key, and /health reports the current
// state, so no cache may keep any of them.
var noStore = httpcache.NoStoreMiddleware

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": version.Version})
}
