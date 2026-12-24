package server

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"x-rest-api/internal/httpcache"
	"x-rest-api/internal/logging"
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
	refreshing  sync.Mutex   // held while a refresh triggerRefresh started runs
	refreshedAt atomic.Int64 // UnixNano of the last successful automatic refresh; 0 before one
	feedCache   *feedCache
	accessLog   io.Writer // where the request access log goes; stdout
	mediaLimit  int64     // largest file POST /v1/media takes, in bytes
	metrics     metrics   // what /metrics reports
}

// queryIDRefreshGap is the least time between automatic queryId refreshes. An op
// whose queryId lives in a lazy chunk the refresh does not read keeps answering
// "Query not found", so without a gap every request to it would scan x.com again.
const queryIDRefreshGap = 15 * time.Minute

// NewServer builds the REST API server.
func NewServer(st *store.Store, sess *xapi.Session) *Server {
	return &Server{store: st, sess: sess, pool: NewPool(st), feedCache: newFeedCache(), accessLog: os.Stdout, mediaLimit: maxMediaBytes}
}

// SetRefresh wires the queryId refresh callback, triggered when x.com reports the
// GraphQL features are stale (error code 336) or does not know a queryId (404
// "Query not found").
func (s *Server) SetRefresh(fn func() (int, error)) { s.refresh = fn }

// RefreshQueryIDs runs the refresh callback and counts its result. Every
// refresh goes through it: the hourly one, the one a stale reply triggers and
// the admin panel's.
func (s *Server) RefreshQueryIDs() (int, error) {
	n, err := s.refresh()
	s.metrics.refresh(err)
	return n, err
}

// RunQueryIDRefreshLoop refreshes queryIds at startup and then every hour while
// SettingAutoRefreshQueryIDs is on. It runs in its own goroutine; a refresh
// failure is logged and the next hour retries. When ctx ends it waits for the
// refresh a stale reply started and lets no reply start another, so no automatic
// refresh uses the database after it returns.
func (s *Server) RunQueryIDRefreshLoop(ctx context.Context) {
	s.refreshQueryIDsIfEnabled()
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			s.refreshing.Lock()
			return
		case <-t.C:
			s.refreshQueryIDsIfEnabled()
		}
	}
}

// refreshQueryIDsIfEnabled runs one queryId refresh when the operator enabled
// the hourly loop. A success updates refreshedAt, so a request-triggered
// refresh does not repeat it inside queryIDRefreshGap.
func (s *Server) refreshQueryIDsIfEnabled() {
	if s.refresh == nil || !s.store.GetSettingBool(store.SettingAutoRefreshQueryIDs, false) {
		return
	}
	n, err := s.RefreshQueryIDs()
	if err != nil {
		logging.Errorf(context.Background(), "queryid refresh (hourly): %v", err)
		return
	}
	s.refreshedAt.Store(time.Now().UnixNano())
	logging.Infof(context.Background(), "queryid refresh (hourly): %d ids", n)
}

// triggerRefresh runs the queryId refresh once, skipping if one is in flight or a
// successful one ran less than queryIDRefreshGap ago, so a burst of stale replies
// does not stampede x.com. A failed refresh starts no gap. The admin panel's
// manual refresh calls the refresh function directly and is not limited.
func (s *Server) triggerRefresh() {
	if s.refresh == nil || s.refreshedRecently() || !s.refreshing.TryLock() {
		return
	}
	go func() {
		defer s.refreshing.Unlock()
		n, err := s.RefreshQueryIDs()
		if err != nil {
			logging.Errorf(context.Background(), "queryid refresh (triggered by a stale queryId or features): %v", err)
			return
		}
		s.refreshedAt.Store(time.Now().UnixNano())
		logging.Infof(context.Background(), "queryid refresh (triggered by a stale queryId or features): %d ids", n)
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
	// Raw marks a read that answers x.com's unparsed reply when Accept asks for
	// the raw media type.
	Raw bool
	// Count is the X-Count range; nil when the route takes no X-Count.
	Count *countRange
	// Cursor documents X-Cursor; empty when the route takes no X-Cursor.
	Cursor string
	// write marks a route built by writeRoute: it answers JSON only.
	write bool
}

// cursorDoc documents X-Cursor on reads that page.
const cursorDoc = "Pagination cursor: the X-Next-Cursor (next_cursor in JSON) of the previous reply; the list ends when a reply carries none. A raw reply carries no X-Next-Cursor: the next cursor is in x.com's reply, the Bottom cursor entry on timelines and slice_info.next_cursor on slice lists (community members, articles)."

// rawCursorDoc documents X-Cursor on routes that always answer with x.com's
// raw reply.
const rawCursorDoc = "x.com's cursor from the previous reply: the Bottom cursor entry on timelines, slice_info.next_cursor on slice lists."

// followRequestCursorDoc documents the integer cursor of the follow request lists.
const followRequestCursorDoc = "Pagination cursor: the X-Next-Cursor of the previous page, an integer; the list ends when a reply carries none."

// Count ranges of the routes whose X-Count differs from listCount.
var (
	exploreCount    = &countRange{defaultCount, 100, "With the raw media type only: page size sent to x.com, 1 to 100 (default 40)."}
	storiesCount    = &countRange{defaultCount, maxStoryCount, "Stories to return, 1 to 250 (default 40). There is no cursor: 250 is all x.com returns."}
	callPeopleCount = &countRange{defaultCallPeople, maxCallPeople, "People to return, 1 to 50 (default 8)."}
)

// raw marks a read that answers x.com's unparsed reply under the raw media type.
func (r apiRoute) raw() apiRoute { r.Raw = true; return r }

// paged gives a read X-Count with range c and the standard X-Cursor.
func (r apiRoute) paged(c *countRange) apiRoute {
	r.Count, r.Cursor = c, cursorDoc
	return r
}

// counted gives a read X-Count with range c and no cursor.
func (r apiRoute) counted(c *countRange) apiRoute { r.Count = c; return r }

// cursored gives a read X-Cursor described by desc and no X-Count.
func (r apiRoute) cursored(desc string) apiRoute { r.Cursor = desc; return r }

// filtered gives a read the JSON body whose type body has. The route is POST,
// but it stays a read: it takes no write gate, rotates accounts and keeps the
// reply forms of its payload.
func (r apiRoute) filtered(body any) apiRoute { r.RequestBody = body; return r }

// partial marks a batch read that can answer a part of its users and name the
// rest (writePartial).
func (r apiRoute) partial() apiRoute { r.UnreadUsers = true; return r }

// form gives a write a multipart body with these fields instead of a JSON body.
func (r apiRoute) form(fields []openapi.FormField) apiRoute { r.Form = fields; return r }

// mediaForm is the multipart body uploadMedia reads.
var mediaForm = []openapi.FormField{
	{Name: "file", Desc: "The media file, at most 512 MiB: JPEG, PNG, GIF, WebP, BMP, MP4 or MOV. The server reads the type from the content and ignores the Content-Type of the part.", Required: true, File: true},
	{Name: "alt_text", Desc: "Alt text of the media: at most 1000 UTF-16 code units, not blank."},
}

// optional marks a filtered read whose body fields are all optional.
func (r apiRoute) optional() apiRoute { r.OptionalBody = true; return r }

// finish derives each row's media types and header docs from its paging and
// payload, and wraps its handler in the negotiation, so the route table states
// a row's format once and the document and the handler both follow it.
func finish(rs []apiRoute) []apiRoute {
	for i := range rs {
		rt := &rs[i]
		rt.Produces = produces(*rt)
		rt.NextCursor = rt.Cursor != ""
		if rt.Count != nil {
			rt.Params = append(rt.Params, openapi.Param{Name: "X-Count", In: "header", Type: "integer", Desc: rt.Count.desc + " Any other value is a 400."})
		}
		if rt.Cursor != "" {
			rt.Params = append(rt.Params, openapi.Param{Name: "X-Cursor", In: "header", Type: "string", Desc: rt.Cursor})
		}
		rt.Handler = rt.negotiated()
	}
	return rs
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
		return with(route("GET", p, sum, tweets, nil).raw().paged(listCount), h)
	}
	usersList := func(p, sum string, h http.HandlerFunc) apiRoute {
		return with(route("GET", p, sum, []xapi.XUser{}, nil).raw().paged(listCount), h)
	}

	rs := []apiRoute{
		with(route("GET", "/v1/users/{handle}", "Profile by handle or numeric id", xapi.XUser{}, nil).raw(), s.getUser),
		with(route("GET", "/v1/users/{handle}/id", "Resolve one handle or numeric id to {id, username}", xapi.UserIdentity{}, nil), s.userID),
		list("/v1/users/{handle}/tweets", "A user's posts", s.readTweets("handle", "UserTweets", (*xapi.XClient).UserTweets)),
		with(accountless(route("GET", "/v1/users/{handle}/tweets/syndication", "Up to about 100 of a user's posts that x.com picked for its embedded profile timeline, read with no account. Not the newest posts and not in date order; one page, no cursor; long posts are cut at about 280 characters with no mark. x.com allows 30 of these reads per 15 minutes from one IP. After x.com refuses, or after the last read of a window, the route answers 429 with Retry-After until x.com's reset time and does not ask x.com in that time.", tweets, nil)), s.syndicationProfile),
		list("/v1/users/{handle}/replies", "A user's posts and replies", s.readTweets("handle", "UserTweetsAndReplies", (*xapi.XClient).UserReplies)),
		list("/v1/users/{handle}/replies-only", "A user's replies only", s.readTweets("handle", "UserRepliesTimeline", (*xapi.XClient).UserRepliesOnly)),
		list("/v1/users/{handle}/reposts", "A user's reposts", s.readTweets("handle", "UserRepostsTimeline", (*xapi.XClient).UserReposts)),
		list("/v1/users/{handle}/posts-only", "A user's own posts without reposts, newest first", s.userOriginals(false)),
		list("/v1/users/{handle}/posts-only/popular", "A user's own posts without reposts in x.com's popular order, most-liked first (x.com ranks them; like counts are not strictly descending across pages)", s.userOriginals(true)),
		list("/v1/users/{handle}/media", "A user's media posts", s.readTweets("handle", "UserMedia", (*xapi.XClient).UserMedia)),
		list("/v1/users/{handle}/highlights", "A user's highlights", s.readTweets("handle", "UserHighlightsTweets", (*xapi.XClient).UserHighlights)),
		list("/v1/users/{handle}/article-tweets", "A user's posts that carry long-form Articles (the profile's Articles tab), for any user", s.readTweets("handle", "UserArticlesTweets", (*xapi.XClient).UserArticleTweets)),
		list("/v1/users/{handle}/likes", "A user's liked posts", s.readTweets("handle", "Likes", (*xapi.XClient).Likes)),
		list("/v1/users/{handle}/mentions", "Tweets mentioning a user", s.userMentions),
		usersList("/v1/users/{handle}/followers", "A user's followers", s.readUsers("handle", "Followers", (*xapi.XClient).Followers)),
		usersList("/v1/users/{handle}/following", "Who a user follows", s.readUsers("handle", "Following", (*xapi.XClient).Following)),
		usersList("/v1/users/{handle}/verified-followers", "A user's verified followers", s.readUsers("handle", "BlueVerifiedFollowers", (*xapi.XClient).VerifiedFollowers)),
		usersList("/v1/users/{handle}/followers-you-know", "A user's followers that your account follows (account-scoped)", s.followersYouKnow),
		usersList("/v1/users/{handle}/subscriptions", "Creators a user subscribes to", s.readUsers("handle", "UserCreatorSubscriptions", (*xapi.XClient).Subscriptions)),
		usersList("/v1/users/{handle}/affiliates", "A user's business-profile affiliates", s.readUsers("handle", "UserBusinessProfileTeamTimeline", (*xapi.XClient).Affiliates)),
		with(route("GET", "/v1/users/{handle}/about", "Account origin, username history, identity verification", xapi.AccountAbout{}, nil).raw(), s.userAbout),
		with(route("GET", "/v1/users/{handle}/xchat", "Whether a user has set up XChat (how many XChat public keys the user has registered; no key material) and the user's chat permissions as x.com shows them to the account that serves the read, so they can differ between accounts; pin one with X-Account. No raw form, because x.com's reply carries the keys", xapi.XChatStatus{}, nil), s.userXChat),
		with(route("GET", "/v1/users/{handle}/translation", "Grok's English translation of a user's profile description; 404 when the profile has no description", xapi.GrokTranslation{}, nil), s.userTranslation),
		with(route("GET", "/v1/users/{handle}/translation/{lang}", "Grok's translation of a user's profile description into {lang}, one of the 47 x.com web languages (de, ja, zh-cn, msa, fil, en-gb, ...); any other code is a 400. 404 when the profile has no description", xapi.GrokTranslation{}, nil), s.userTranslation),

		with(route("POST", "/v1/users/lookup", "Look up many profiles by numeric ids or by handles, not both; the raw reply is given for ids only", []xapi.XUser{}, nil).filtered(lookupBody{}).raw(), s.usersByIDs),
		with(route("POST", "/v1/users/identities", "Bulk resolve ids to usernames or handles to ids ({id, username}); send ids or handles, not both", []xapi.UserIdentity{}, nil).filtered(lookupBody{}), s.usersResolve),
		with(route("POST", "/v1/users/latest-tweets", "Most recent tweet of each user, by ids and handles together (at most 100 users; one x.com request per user, one after another). An unknown user is skipped. When the accounts run out of requests, the reply holds the users read so far and names the rest in X-Unread-Users", tweets, nil).filtered(lookupBody{}).partial(), s.usersLatest),

		with(route("GET", "/v1/tweets/{tweetId}", "Focal tweet with its reply thread; 404 when x.com withholds the tweet (the message is x.com's sentence, which follows the serving account's access)", xapi.TweetThread{}, nil).raw(), numericID("tweetId", s.getTweet)),
		with(route("GET", "/v1/tweets/{tweetId}/single", "A single tweet without its thread", xapi.Tweet{}, nil).raw(), numericID("tweetId", s.getTweetResult)),
		with(route("GET", "/v1/tweets/{tweetId}/thread", "The author's self-thread the tweet belongs to, root first; 404 like /v1/tweets/{tweetId} when x.com does not serve the tweet", tweets, nil).raw(), numericID("tweetId", s.tweetThread)),
		with(route("GET", "/v1/tweets/{tweetId}/replies", "Direct replies to a tweet in x.com's default ranking (relevance); 404 like /v1/tweets/{tweetId} when x.com does not serve the tweet", tweets, nil).raw(), numericID("tweetId", s.tweetReplies)),
		with(route("GET", "/v1/tweets/{tweetId}/replies/{sort}", "Direct replies to a tweet ranked by {sort}: relevance, recency or likes (any other value is a 400); 404 like /v1/tweets/{tweetId} when x.com does not serve the tweet", tweets, nil).raw(), numericID("tweetId", s.tweetReplies)),
		list("/v1/tweets/{tweetId}/quotes", "Tweets quoting a tweet", numericID("tweetId", s.tweetQuotes)),
		list("/v1/tweets/{tweetId}/hidden", "Hidden replies under a tweet (account-scoped)", numericID("tweetId", s.hiddenReplies)),
		with(route("GET", "/v1/tweets/{tweetId}/notes", "Community notes on a tweet, including proposals", xapi.CommunityNotes{}, nil).raw(), numericID("tweetId", s.tweetNotes)),
		with(accountless(route("POST", "/v1/tweets/{tweetId}/oembed", "x.com's oEmbed embed HTML for a tweet, read with no account; 404 when x.com has no tweet to embed. x.com embeds the original tweet for a repost id. Every body field is optional; an empty body takes x.com's defaults.", xapi.OEmbed{}, nil)).filtered(oembedBody{}).optional(), numericID("tweetId", s.tweetOEmbed)),
		with(route("GET", "/v1/community-notes/timeline", "Tweets on the Community Notes home page: recent tweets with a note rated helpful", []xapi.Tweet{}, nil).raw(), s.notesTimeline),
		with(route("GET", "/v1/community-notes/public-data", "Download links of the latest Community Notes public data files (notes, ratings, status history, enrollment)", xapi.NotesPublicData{}, nil).raw(), s.notesPublicData),
		with(route("GET", "/v1/community-notes/contributors/{alias}", "A Community Notes contributor's profile and counts by alias (case-sensitive); 404 for an alias x.com has no contributor under", xapi.NoteContributor{}, nil).raw(), s.noteContributor),
		with(route("GET", "/v1/community-notes/contributors/{alias}/notes", "Notes a contributor wrote; empty for a contributor with no notes, 404 for an alias x.com has no contributor under", []xapi.CommunityNoteEntry{}, nil).raw().paged(listCount), s.contributorNotes),
		with(route("GET", "/v1/community-notes/{noteId}", "One Community Note by id, with the tweet it is on; 404 for an id x.com has no note under", xapi.CommunityNoteEntry{}, nil).raw(), numericID("noteId", s.communityNote)),
		with(route("GET", "/v1/tweets/{tweetId}/history", "A tweet's edit history (raw)", map[string]any{}, nil).raw(), numericID("tweetId", s.tweetHistory)),
		with(route("GET", "/v1/tweets/{tweetId}/translation", "A tweet's English machine translation by the web client's Translate post (Google)", xapi.Translation{}, nil), numericID("tweetId", s.tweetTranslation)),
		with(route("GET", "/v1/tweets/{tweetId}/translation/{lang}", "A tweet's machine translation by the web client's Translate post (Google) into {lang}, a code such as de or pt-br; a code x.com does not translate into is a 400", xapi.Translation{}, nil), numericID("tweetId", s.tweetTranslation)),
		with(route("GET", "/v1/tweets/{tweetId}/grok-translation", "Grok's English translation of a tweet. Grok sends no source_language and answers a deleted or protected tweet with x.com's own 500 error (code 131)", xapi.Translation{}, nil), numericID("tweetId", s.tweetGrokTranslation)),
		with(route("GET", "/v1/tweets/{tweetId}/grok-translation/{lang}", "Grok's translation of a tweet into {lang}, one of the 47 x.com web languages (de, ja, zh-cn, msa, fil, en-gb, ...); any other code is a 400. A deleted or protected tweet gets x.com's own 500 error (code 131)", xapi.Translation{}, nil), numericID("tweetId", s.tweetGrokTranslation)),
		with(route("GET", "/v1/tweets/{tweetId}/note-translation", "Grok's English translation of the community note the tweet shows; 404 when the tweet shows none", xapi.GrokTranslation{}, nil), numericID("tweetId", s.tweetNoteTranslation)),
		usersList("/v1/tweets/{tweetId}/retweeters", "Users who reposted a tweet", numericID("tweetId", s.getRetweeters)),
		usersList("/v1/tweets/{tweetId}/likers", "Users who liked a tweet", numericID("tweetId", s.getLikers)),
		with(route("POST", "/v1/tweets/lookup", "Look up many tweets by numeric id", tweets, nil).filtered(tweetLookupBody{}).raw(), s.tweetsByIDs),

		with(route("POST", "/v1/tweets/search", "Keyword and filter search for tweets; q or one filter is required", tweets, nil).filtered(tweetSearchBody{}).raw().paged(listCount), s.search),
		with(route("POST", "/v1/users/search", "Keyword and filter search for users; q or one filter is required", []xapi.XUser{}, nil).filtered(searchFilterBody{}).raw().paged(listCount), s.searchPeople),
		with(route("POST", "/v1/communities/tweets/search", "Search the posts of every Community, as the Communities tab does", tweets, nil).filtered(communityPostSearchBody{}).raw().paged(listCount), s.searchCommunityPosts),
		with(route("GET", "/v1/lists/{listId}", "List metadata", xapi.List{}, nil).raw(), numericID("listId", s.listInfo)),
		list("/v1/lists/{listId}/tweets", "List timeline", numericID("listId", s.listTweets)),
		usersList("/v1/lists/{listId}/members", "List members", numericID("listId", s.readUsersID("listId", "ListMembers", "listId", (*xapi.XClient).ListMembers))),
		usersList("/v1/lists/{listId}/subscribers", "List subscribers", numericID("listId", s.readUsersID("listId", "ListSubscribers", "listId", (*xapi.XClient).ListSubscribers))),
		with(route("GET", "/v1/users/{handle}/lists", "Lists a user owns", []xapi.List{}, nil).raw().paged(listCount), s.userLists),
		with(route("GET", "/v1/users/{handle}/lists/{slug}", "List metadata by the owner's handle and the list's slug", xapi.List{}, nil), s.listBySlug),
		with(route("GET", "/v1/users/{handle}/list-memberships", "Lists a user is a member of (a page holds about 20 lists; is_member does not describe this user)", []xapi.List{}, nil).raw().paged(listCount), s.userListMemberships),
		writeRoute(route("POST", "/v1/lists", "Create a list", map[string]any{}, nil), createListBody{}, 201, s.createList),
		writeRoute(route("PATCH", "/v1/lists/{listId}", "Update a list's name/description/visibility", writeOK, nil), updateListBody{}, 200, numericID("listId", s.updateList)),
		writeRoute(route("DELETE", "/v1/lists/{listId}", "Delete a list", writeOK, nil), nil, 200, numericID("listId", s.deleteList)),
		writeRoute(route("POST", "/v1/lists/{listId}/members", "Add a member to a list", writeOK, nil), listMemberBody{}, 200, numericID("listId", s.listAddMember)),
		writeRoute(route("DELETE", "/v1/lists/{listId}/members/{userId}", "Remove a member from a list", writeOK, nil), nil, 200, numericID("listId", s.listRemoveMember)),
		writeRoute(route("POST", "/v1/lists/{listId}/mute", "Mute a list", writeOK, nil), nil, 200, numericID("listId", s.muteList)),
		writeRoute(route("DELETE", "/v1/lists/{listId}/mute", "Unmute a list", writeOK, nil), nil, 200, numericID("listId", s.unmuteList)),
		writeRoute(route("POST", "/v1/communities/{communityId}/membership", "Join an open community", writeOK, nil), nil, 200, numericID("communityId", s.joinCommunity)),
		writeRoute(route("DELETE", "/v1/communities/{communityId}/membership", "Leave a community", writeOK, nil), nil, 200, numericID("communityId", s.leaveCommunity)),
		writeRoute(route("POST", "/v1/lists/{listId}/subscription", "Subscribe to a list", writeOK, nil), nil, 200, numericID("listId", s.subscribeList)),
		writeRoute(route("DELETE", "/v1/lists/{listId}/subscription", "Unsubscribe from a list", writeOK, nil), nil, 200, numericID("listId", s.unsubscribeList)),
		with(route("POST", "/v1/communities/search", "Search communities by keyword (raw)", map[string]any{}, nil).filtered(keywordBody{}).raw().cursored(rawCursorDoc), s.searchCommunities),
		list("/v1/communities/{communityId}/tweets", "Community timeline", numericID("communityId", s.communityTweets)),
		list("/v1/communities/{communityId}/media", "Community media-only timeline", numericID("communityId", s.communityMedia)),
		list("/v1/communities/{communityId}/hashtags/{tag}", "Community timeline filtered to one hashtag", numericID("communityId", s.communityHashtag)),
		usersList("/v1/communities/{communityId}/members", "Community members", numericID("communityId", s.readUsersID("communityId", "membersSliceTimeline_Query", "communityId", (*xapi.XClient).CommunityMembers))),
		usersList("/v1/communities/{communityId}/moderators", "Community moderators", numericID("communityId", s.readUsersID("communityId", "moderatorsSliceTimeline_Query", "communityId", (*xapi.XClient).CommunityModerators))),
		with(route("GET", "/v1/communities/{communityId}", "Community details: counts, join and invite policies, rules, banner, creator, admin and a members preview; role is the answering account's role (pin it with X-Account). 404 for an id x.com has no Community for", xapi.Community{}, nil).raw(), numericID("communityId", s.communityInfo)),
		with(route("GET", "/v1/trends", "Trends of the trending category (raw)", map[string]any{}, nil).raw().counted(rawPageCount).cursored(rawCursorDoc), s.trends),
		with(route("GET", "/v1/trends/categories/{category}", "Trends of one category (raw): trending, news, sport or entertainment, or a literal timeline id, percent-encoded (%2F for a /)", map[string]any{}, nil).raw().counted(rawPageCount).cursored(rawCursorDoc), s.trends),
		with(route("GET", "/v1/trends/sidebar", "Personalized \"What's happening\" trends (ExploreSidebar)", []xapi.Trend{}, nil).raw(), s.sidebarTrends),
		with(route("GET", "/v1/trends/locations/{woeid}", "Trends of one place by its WOEID (REST 1.1 trends/place): about 50 trends, each with its decoded search query and x.com's post count (null when x.com gives none); 1 is worldwide, /v1/trends/locations lists the others. 404 for a WOEID x.com has no trends for", xapi.PlaceTrends{}, nil), s.placeTrends(false)),
		with(route("GET", "/v1/trends/locations/{woeid}/without-hashtags", "Trends of one place by its WOEID like /v1/trends/locations/{woeid}, hashtag trends left out", xapi.PlaceTrends{}, nil), s.placeTrends(true)),
		with(route("GET", "/v1/trends/locations", "Every place x.com keeps trends for, with its WOEID (REST 1.1 trends/available), in one reply", []xapi.TrendLocation{}, nil), s.trendLocations),
		with(route("GET", "/v1/trends/locations/closest/{lat}/{long}", "The place x.com keeps trends for that is closest to the coordinates (REST 1.1 trends/closest): {lat} in degrees from -90 to 90, {long} from -180 to 180", []xapi.TrendLocation{}, nil), s.closestTrendLocations),
		with(route("GET", "/v1/explore", "Explore \"For You\" trends, incl. AI news stories (ExplorePage); an AI story carries trend_id", []xapi.Trend{}, nil).raw().counted(exploreCount).cursored("With the raw media type only: x.com's cursor from the previous raw reply (its Bottom cursor entry)."), s.explore),
		with(route("GET", "/v1/trends/ai/{trendId}", "AI \"Today's News\" story: x.com's AI-written title and summary, topics, last update and its Top and Latest post timeline ids; {trendId} is a trend_id from /v1/explore or /v1/trends/stories. 404 for an id x.com has no story for", xapi.AITrend{}, nil).raw(), numericID("trendId", s.aiTrend)),
		list("/v1/trends/ai/{trendId}/posts", "Posts of an AI \"Today's News\" story, from its Top timeline; 404 for an id x.com has no story for", numericID("trendId", s.aiTrendPosts(xapi.AITrendTop))),
		list("/v1/trends/ai/{trendId}/posts/latest", "Posts of an AI \"Today's News\" story, from its Latest timeline; 404 for an id x.com has no story for", numericID("trendId", s.aiTrendPosts(xapi.AITrendLatest))),
		with(route("GET", "/v1/trends/stories", "Stories of the \"Top Stories\" topic, the topic of x.com's \"Today's News\" sidebar (useStoryTopicQuery); each trend_id opens the story at /v1/trends/ai/{trendId}", []xapi.AIStory{}, nil).raw().counted(storiesCount), s.aiStories),
		with(route("GET", "/v1/trends/stories/{topic}", "Stories of a \"Today's News\" topic by name, case-sensitive and percent-encoded (\"For You\", \"News\" and \"Sports\" return stories); x.com answers a name it does not know with an empty list", []xapi.AIStory{}, nil).raw().counted(storiesCount), s.aiStories),
		with(route("GET", "/v1/topics/{topicId}", "Topic name, description and icon by numeric id; following and not_interested are the answering account's state (pin it with X-Account)", xapi.Topic{}, nil).raw(), s.topicInfo),
		with(route("POST", "/v1/me/analytics/overview", "Your account analytics overview (account-scoped); the body is optional", xapi.AccountAnalytics{}, nil).filtered(overviewBody{}).optional().raw(), s.accountAnalytics),
		with(route("GET", "/v1/me/notifications", "Notifications timeline (raw, account-scoped)", map[string]any{}, nil).raw().counted(rawPageCount).cursored(rawCursorDoc), s.notifications),
		with(route("GET", "/v1/me/spaces/live", "Live Spaces from your network (account-scoped)", []xapi.LiveSpace{}, nil), s.liveSpaces),
		with(route("GET", "/v1/spaces/{spaceId}", "Space info by id", xapi.Space{}, nil).raw(), s.spaceInfo),
		with(route("GET", "/v1/spaces/{spaceId}/stream", "A Space's live stream status", xapi.LiveStreamStatus{}, nil), s.spaceStream),
		with(route("GET", "/v1/broadcasts/{broadcastId}", "Live video Broadcast by id", xapi.Broadcast{}, nil).raw(), s.broadcastInfo),
		with(route("GET", "/v1/broadcasts/{broadcastId}/stream", "A Broadcast's live stream status", xapi.LiveStreamStatus{}, nil), s.broadcastStream),
		with(route("GET", "/v1/hashflags", "Active hashflag emojis (hashmojis)", []xapi.Hashflag{}, nil), s.hashflags),
		with(route("POST", "/v1/jobs/search", "Search X Jobs", []xapi.Job{}, nil).filtered(jobSearchBody{}).optional().paged(&countRange{defaultCount, maxCount, "Jobs to ask x.com for, 1 to 200 (default 40)."}), s.jobSearch),
		with(route("POST", "/v1/jobs/locations/search", "Job location suggestions", []xapi.JobLocation{}, nil).filtered(jobLocationsBody{}).optional(), s.jobLocations),
		with(route("GET", "/v1/jobs/{jobId}", "Job details by id", xapi.Job{}, nil), s.jobDetails),
		with(route("GET", "/v1/dm/inbox", "Direct message inbox (account-scoped)", xapi.Inbox{}, nil).cursored("Inbox pagination cursor (min_entry_id from a previous page)."), s.dmInbox),
		with(route("GET", "/v1/dm/conversations/{conversationId}", "A DM conversation (account-scoped)", xapi.Conversation{}, nil).cursored("Load older history (oldest message id from a previous page)."), s.dmConversation),
		writeRoute(route("DELETE", "/v1/dm/conversations/{conversationId}", "Delete (leave) a DM conversation", writeOK, nil), nil, 200, s.deleteConversation),
		writeRoute(route("POST", "/v1/dm/conversations/{conversationId}/messages", "Send a direct message", xapi.DirectMessage{}, nil), sendDMBody{}, 201, s.sendDM),
		writeRoute(route("POST", "/v1/dm/users/{userId}/messages", "Send a direct message to a user by numeric id; x.com opens the conversation when there is none. The account first asks x.com whether the user takes its messages: 403 when not (nothing is sent), 404 for an id with no account", xapi.DirectMessage{}, nil), sendDMBody{}, 201, numericID("userId", s.sendUserDM)),
		with(route("GET", "/v1/me/bookmarks/folders", "Bookmark folders (raw, account-scoped)", map[string]any{}, nil).raw().cursored(rawCursorDoc), s.bookmarkFolders),
		list("/v1/me/bookmarks/folders/{folderId}", "Tweets in a bookmark folder (account-scoped)", numericID("folderId", s.bookmarkFolderTweets)),
		writeRoute(route("POST", "/v1/me/bookmarks/folders", "Create a bookmark folder (X Premium; 403 for an account without folders). name is trimmed, at most 25 UTF-16 code units and not blank", xapi.BookmarkFolder{}, nil), folderNameBody{}, 201, s.createBookmarkFolder),
		writeRoute(route("PATCH", "/v1/me/bookmarks/folders/{folderId}", "Rename a bookmark folder; name follows the rules of POST /v1/me/bookmarks/folders", xapi.BookmarkFolder{}, nil), folderNameBody{}, 200, numericID("folderId", s.editBookmarkFolder)),
		writeRoute(route("DELETE", "/v1/me/bookmarks/folders/{folderId}", "Delete a bookmark folder; its tweets stay bookmarked", writeOK, nil), nil, 200, numericID("folderId", s.deleteBookmarkFolder)),
		writeRoute(route("POST", "/v1/me/bookmarks/folders/{folderId}/tweets/{tweetId}", "Put a tweet in a bookmark folder", writeOK, nil), nil, 200, numericID("folderId", s.addTweetToBookmarkFolder)),
		writeRoute(route("DELETE", "/v1/me/bookmarks/folders/{folderId}/tweets/{tweetId}", "Take a tweet out of a bookmark folder", writeOK, nil), nil, 200, numericID("folderId", s.removeTweetFromBookmarkFolder)),
		list("/v1/me/bookmarks", "Bookmarks (account-scoped)", s.bookmarks),
		list("/v1/me/home", "Home feed, ranked For You (account-scoped)", s.home(false)),
		list("/v1/me/home/following", "Home feed, the chronological Following timeline (account-scoped)", s.home(true)),
		with(route("GET", "/v1/me/suggestions", "Who-to-follow recommendations (account-scoped)", []xapi.XUser{}, nil).paged(listCount), s.suggestions(false)),
		with(route("GET", "/v1/me/suggestions/creators", "Who-to-follow recommendations limited to creators (account-scoped)", []xapi.XUser{}, nil).paged(listCount), s.suggestions(true)),
		with(route("GET", "/v1/me/blocks", "Blocked accounts (account-scoped)", []xapi.XUser{}, nil).paged(listCount), s.blockedAccounts),
		with(route("GET", "/v1/me/mutes", "Muted accounts (account-scoped)", []xapi.XUser{}, nil).paged(listCount), s.mutedAccounts),
		with(route("GET", "/v1/me/follow-requests/incoming", "Users waiting for the account to accept their follow request, which a protected account receives (account-scoped). One page of up to 100 users per call", []xapi.XUser{}, nil).cursored(followRequestCursorDoc), s.followRequests(xapi.FollowRequestsIncoming)),
		with(route("GET", "/v1/me/follow-requests/outgoing", "Protected users the account asked to follow and that have not answered (account-scoped). One page of up to 100 users per call", []xapi.XUser{}, nil).cursored(followRequestCursorDoc), s.followRequests(xapi.FollowRequestsOutgoing)),
		with(route("GET", "/v1/me", "Your own profile (account-scoped)", xapi.XUser{}, nil).raw(), s.accountMe),
		with(route("GET", "/v1/me/lists", "Your own lists (account-scoped)", []xapi.List{}, nil).paged(listCount), s.ownLists),
		with(route("GET", "/v1/me/articles", "Your own published long-form Articles (account-scoped; x.com returns only the signed-in account's own Articles)", []xapi.Article{}, nil).raw().paged(listCount), s.myArticles("Published")),
		with(route("GET", "/v1/me/articles/drafts", "Your own draft long-form Articles (account-scoped)", []xapi.Article{}, nil).raw().paged(listCount), s.myArticles("Draft")),
		with(route("POST", "/v1/me/analytics", "Account analytics by metric (account-scoped); the body is optional", map[string]any{}, nil).filtered(analyticsBody{}).optional().raw(), s.analytics),

		writeRoute(route("POST", "/v1/media", "Upload media (multipart field 'file', at most 512 MiB); returns media_id. The file must be JPEG, PNG, GIF, WebP, BMP, MP4 or MOV by its content, else 400. An optional field 'alt_text' sets the alt text, under the rules of POST /v1/media/{mediaId}/alt-text", map[string]any{}, nil), nil, 201, s.uploadMedia).form(mediaForm),
		writeRoute(route("POST", "/v1/media/{mediaId}/alt-text", "Set the alt text of media the account uploaded, before a tweet attaches it: after that x.com answers 200 but the tweet keeps its alt text. text is at most 1000 UTF-16 code units (a character outside the Basic Multilingual Plane, such as most emoji, counts as 2) and must not be blank", map[string]any{}, nil), altTextBody{}, 200, numericID("mediaId", s.setAltText)),
		writeRoute(route("POST", "/v1/tweets", "Post a tweet, reply, or quote (optional media_ids). tagged_users tags up to 10 users, by id, in every attached photo or video; x.com drops a user who does not allow tags, so the reply's media tags list the users x.com kept. reply_settings limits who can reply: everyone (the default), following, mentionedUsers, verified, subscribers or MyNetwork. poll attaches a text poll: 2 to 4 non-blank choices of at most 25 characters and duration_minutes from 5 to 10080 (default 1440); a poll needs text and cannot go with media_ids or quote_of, and the reply's card holds the poll. community_id posts the tweet in a community the account belongs to (403 when it does not, 404 for a community x.com does not know) and cannot go with reply_settings; broadcast, which needs community_id, also shows it to the account's followers", xapi.Tweet{}, nil), createTweetBody{}, 201, s.createTweet),
		writeRoute(route("POST", "/v1/tweets/long", "Post a long-form (note) tweet or reply (requires X Premium). The body is at most 1 MiB", xapi.Tweet{}, nil), createNoteBody{}, 201, s.createNote),
		writeRoute(route("POST", "/v1/community-notes", "Write a Community Note on a tweet; 403 when x.com refuses the account the write (a BirdwatchError, such as NoVerifiedPhoneNumber). tags take the classification's reasons; text is at most 280 characters, a link counting as one", map[string]any{}, nil), xapi.NoteInput{}, 201, s.createCommunityNote),
		writeRoute(route("DELETE", "/v1/community-notes/{noteId}", "Delete a Community Note the account wrote", writeOK, nil), nil, 200, numericID("noteId", s.deleteCommunityNote)),
		writeRoute(route("POST", "/v1/community-notes/{noteId}/rating", "Rate a Community Note; 403 when x.com refuses the account the write", map[string]any{}, nil), xapi.RatingInput{}, 200, numericID("noteId", s.rateCommunityNote)),
		writeRoute(route("DELETE", "/v1/community-notes/{noteId}/rating", "Delete the account's rating of a Community Note", writeOK, nil), nil, 200, numericID("noteId", s.deleteCommunityNoteRating)),
		writeRoute(route("DELETE", "/v1/tweets/{tweetId}", "Delete a tweet", writeOK, nil), nil, 200, numericID("tweetId", s.deleteTweet)),
		writeRoute(route("POST", "/v1/tweets/{tweetId}/like", "Like a tweet", writeOK, nil), nil, 200, numericID("tweetId", s.likeTweet)),
		writeRoute(route("DELETE", "/v1/tweets/{tweetId}/like", "Remove a like", writeOK, nil), nil, 200, numericID("tweetId", s.unlikeTweet)),
		writeRoute(route("POST", "/v1/tweets/{tweetId}/vote", "Vote in a tweet's poll (choice is the 1-based option number)", xapi.Poll{}, nil), pollVoteBody{}, 200, numericID("tweetId", s.voteTweet)),
		writeRoute(route("POST", "/v1/tweets/{tweetId}/retweet", "Repost a tweet", writeOK, nil), nil, 201, numericID("tweetId", s.retweet)),
		writeRoute(route("DELETE", "/v1/tweets/{tweetId}/retweet", "Remove a repost", writeOK, nil), nil, 200, numericID("tweetId", s.unretweet)),
		writeRoute(route("POST", "/v1/tweets/{tweetId}/bookmark", "Bookmark a tweet", writeOK, nil), nil, 200, numericID("tweetId", s.createBookmark)),
		writeRoute(route("DELETE", "/v1/tweets/{tweetId}/bookmark", "Remove a bookmark", writeOK, nil), nil, 200, numericID("tweetId", s.deleteBookmark)),
		writeRoute(route("POST", "/v1/tweets/{tweetId}/pin", "Pin one of your tweets to your profile", writeOK, nil), nil, 200, numericID("tweetId", s.pinTweet)),
		writeRoute(route("DELETE", "/v1/tweets/{tweetId}/pin", "Unpin a tweet from your profile", writeOK, nil), nil, 200, numericID("tweetId", s.unpinTweet)),
		writeRoute(route("PUT", "/v1/tweets/{tweetId}/reply-settings", "Change who can reply to one of your tweets: everyone, following, mentionedUsers, verified, subscribers or MyNetwork, the reply_settings values the tweet reads show. Another account's tweet is 403", writeOK, nil), replySettingsBody{}, 200, numericID("tweetId", s.setReplySettings)),
		writeRoute(route("POST", "/v1/tweets/{tweetId}/hide", "Hide a reply", writeOK, nil), nil, 200, numericID("tweetId", s.hideReply)),
		writeRoute(route("DELETE", "/v1/tweets/{tweetId}/hide", "Unhide a reply", writeOK, nil), nil, 200, numericID("tweetId", s.unhideReply)),
		writeRoute(route("POST", "/v1/users/{handle}/follow", "Follow a user", writeOK, nil), nil, 200, s.followUser),
		writeRoute(route("DELETE", "/v1/users/{handle}/follow", "Unfollow a user", writeOK, nil), nil, 200, s.unfollowUser),
		writeRoute(route("DELETE", "/v1/users/{handle}/follower", "Remove a follower", writeOK, nil), nil, 200, s.removeFollower),
		writeRoute(route("PUT", "/v1/me/follow-requests/incoming/{handle}", "Accept a user's request to follow the account; 409 when the user has no pending request", writeOK, nil), nil, 200, s.acceptFollowRequest),
		writeRoute(route("DELETE", "/v1/me/follow-requests/incoming/{handle}", "Deny a user's request to follow the account; 409 when the user has no pending request", writeOK, nil), nil, 200, s.denyFollowRequest),
		writeRoute(route("DELETE", "/v1/me/follow-requests/outgoing/{handle}", "Cancel the account's own pending request to follow a protected user; 409 when there is none", writeOK, nil), nil, 200, s.cancelFollowRequest),
		writeRoute(route("POST", "/v1/users/{handle}/mute", "Mute a user", writeOK, nil), nil, 200, s.muteUser),
		writeRoute(route("DELETE", "/v1/users/{handle}/mute", "Unmute a user", writeOK, nil), nil, 200, s.unmuteUser),
		writeRoute(route("POST", "/v1/users/{handle}/block", "Block a user", writeOK, nil), nil, 200, s.blockUser),
		writeRoute(route("DELETE", "/v1/users/{handle}/block", "Unblock a user", writeOK, nil), nil, 200, s.unblockUser),
		writeRoute(route("PUT", "/v1/me/username", "Change your @username", writeOK, nil), usernameBody{}, 200, s.changeUsername),
		writeRoute(route("PATCH", "/v1/me/profile", "Update your profile (name/url/location/description)", writeOK, nil), updateProfileBody{}, 200, s.updateProfile),
		writeRoute(route("PUT", "/v1/me/profile/image", "Set your avatar from base64. The body is at most 8 MiB, an image file of about 6 MB", writeOK, nil), imageBody{}, 200, s.updateProfileImage),
		writeRoute(route("PUT", "/v1/me/profile/banner", "Set your banner from base64. The body is at most 8 MiB, an image file of about 6 MB", writeOK, nil), bannerBody{}, 200, s.updateProfileBanner),
		writeRoute(route("PUT", "/v1/me/password", "Change your password (may rotate the session)", writeOK, nil), passwordBody{}, 200, s.changePassword),
		with(route("GET", "/v1/me/scheduled-tweets", "Your scheduled (unsent) tweets (raw, account-scoped)", map[string]any{}, nil).raw(), s.getScheduled),
		with(route("GET", "/v1/me/drafts", "Your saved draft tweets (raw, account-scoped)", map[string]any{}, nil).raw(), s.getDrafts),
		writeRoute(route("POST", "/v1/me/drafts", "Save a draft tweet", map[string]string{}, nil), draftBody{}, 201, s.createDraft),
		writeRoute(route("PATCH", "/v1/me/drafts/{draftId}", "Replace the text of a saved draft; text must not be blank", writeOK, nil), draftBody{}, 200, numericID("draftId", s.editDraft)),
		writeRoute(route("DELETE", "/v1/me/drafts/{draftId}", "Delete a draft tweet", writeOK, nil), nil, 200, numericID("draftId", s.deleteDraft)),
		writeRoute(route("POST", "/v1/me/scheduled-tweets", "Schedule a tweet for a future time; text must not be blank and execute_at (unix seconds) must be in the future", map[string]any{}, nil), scheduleTweetBody{}, 201, s.scheduleTweet),
		writeRoute(route("PATCH", "/v1/me/scheduled-tweets/{scheduledTweetId}", "Replace the text and send time of a scheduled tweet; text and a future execute_at (unix seconds) are both required, because x.com replaces the whole scheduled tweet", writeOK, nil), scheduleTweetBody{}, 200, numericID("scheduledTweetId", s.editScheduled)),
		writeRoute(route("DELETE", "/v1/me/scheduled-tweets/{scheduledTweetId}", "Cancel a scheduled tweet", writeOK, nil), nil, 200, numericID("scheduledTweetId", s.deleteScheduled)),
		writeRoute(route("POST", "/v1/grok/chat", "Chat with Grok (account-scoped). The body is at most 1 MiB", xapi.GrokChatResponse{}, nil), grokChatBody{}, 200, s.grokChat),
		with(route("POST", "/v1/calls/search", "The account's X Calls calendar between from and to (account-scoped): events with one occurrence per repeat; times are unix seconds. x.com adds its holiday calendar as a HolidayEvent. The body is optional", []xapi.CalendarEvent{}, nil).filtered(callWindowBody{}).optional().raw(), s.getCalls),
		with(route("POST", "/v1/users/{handle}/calls/search", "The busy times a user's X Calls calendar shows the account (account-scoped): only times, all_day, status and kind, no titles. The body is optional", []xapi.CalendarEvent{}, nil).filtered(callWindowBody{}).optional().raw(), s.userCalls),
		with(route("POST", "/v1/calls/people/search", "Search the accounts the X Calls app offers to invite (account-scoped)", []xapi.CallUser{}, nil).filtered(callPeopleBody{}).raw().counted(callPeopleCount), s.callPeople),
		with(route("GET", "/v1/calls/calendars", "Google and Outlook calendars linked to the account's X Calls calendar (account-scoped)", []xapi.CalendarLink{}, nil).raw(), s.calendarLinks),
		writeRoute(route("POST", "/v1/calls", "Schedule an X Calls event: start (unix seconds, a multiple of 60) and tz are required, duration_minutes defaults to 60, rrule repeats it; returns the event id and meeting link", xapi.ScheduledCall{}, nil), callCreateBody{}, 201, s.createCall),
		writeRoute(route("PATCH", "/v1/calls/{callId}", "Change an X Calls event: scope (THIS, THIS_AND_FOLLOWING or ALL) is required and occurrence_start (from a calendar read) too unless scope is ALL; fields left out stay, tz goes only with start, rrule \"\" stops a repeat, attendee_user_ids [] leaves only the account invited, as the X Calls app does", writeOK, nil), callUpdateBody{}, 200, numericID("callId", s.updateCall)),
		writeRoute(route("POST", "/v1/calls/{callId}/cancellations", "Cancel X Calls event occurrences named by scope and occurrence_start", writeOK, nil), callCancelBody{}, 200, numericID("callId", s.cancelCall)),
		writeRoute(route("POST", "/v1/calls/{callId}/rsvp", "Answer an X Calls invitation with ACCEPTED, DECLINED or TENTATIVE", writeOK, nil), callRSVPBody{}, 200, numericID("callId", s.rsvpCall)),
		writeRoute(route("PUT", "/v1/calls/{callId}/reminder", "Set the account's reminder on X Calls event occurrences, 0 to 10080 minutes before the start", writeOK, nil), callReminderBody{}, 200, numericID("callId", s.setCallReminder)),
		writeRoute(route("PUT", "/v1/calls/{callId}/metadata", "Replace the account's own color and hidden flag on X Calls event occurrences; an empty color and hidden false clear both", writeOK, nil), callMetadataBody{}, 200, numericID("callId", s.setCallMetadata)),
		writeRoute(route("POST", "/v1/calls/external/rsvp", "Answer an event of a linked Google or Outlook calendar by the provider and external_id a calendar read shows", writeOK, nil), externalRSVPBody{}, 200, s.rsvpExternalCall),
		writeRoute(route("POST", "/v1/calls/calendars/refresh", "Ask x.com to read the linked Google and Outlook calendars again", writeOK, nil), nil, 200, s.refreshCalendars),
		writeRoute(route("DELETE", "/v1/calls/calendars/{provider}", "Remove the linked google or outlook calendar", writeOK, nil), nil, 200, s.unlinkCalendar),
		writeRoute(accountless(route("POST", "/v1/feeds", "Save an RSS feed of a user's posts, a list or a search and get its address, /feeds/{token}, which a feed reader polls with no API key. The address is shown only in this reply; the server keeps only a hash of its token. The feed reads as this key: it answers 404 once the key is disabled or deleted. A feed reads x.com at most once per 5 minutes and is served with Cache-Control max-age=300. It needs no write permission, because it writes nothing to x.com. A search feed needs 'Allow new search feeds' in Settings, because a search feed polls SearchTimeline, which x.com watches for automated traffic.", feedCreated{}, nil)), feedBody{}, 201, s.createFeed),
		with(accountless(route("GET", "/v1/feeds", "This key's saved feeds, without their addresses", []feedInfo{}, nil)), s.listFeeds),
		writeRoute(accountless(route("DELETE", "/v1/feeds/{feedId}", "Delete one of this key's saved feeds; another key's feed is 404", writeOK, nil)), nil, 200, numericID("feedId", s.deleteFeed)),
	}
	return finish(rs)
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
	r.write = true
	r.RequestBody = body
	r.Status = status
	r.Handler = h
	return r
}

// Routes builds the root handler: /health, /ready, /openapi.json and /docs open, /v1
// behind the API key with request logging, and the admin panel mounted at /admin.
// It fails when an OpenAPI document cannot be built, so the server never starts
// serving an empty spec.
func (s *Server) Routes(admin http.Handler) (http.Handler, error) {
	routes := s.v1Routes()
	if err := s.buildSpec(routes); err != nil {
		return nil, err
	}

	r := chi.NewRouter()
	r.Use(s.observeRequests, requestID, s.accessLogger(), middleware.Recoverer)

	// Register GET and HEAD together: chi answers an unregistered HEAD with 405,
	// which breaks a monitor or a proxy that probes with HEAD.
	get := func(pattern string, h http.Handler) {
		r.Method(http.MethodGet, pattern, h)
		r.Method(http.MethodHead, pattern, h)
	}
	get("/health", noStore(http.HandlerFunc(s.health)))
	get("/ready", noStore(http.HandlerFunc(s.ready)))
	// The numbers show how much each route is used, so they need a key like /v1.
	get("/metrics", noStore(s.apiKeyAuth(http.HandlerFunc(s.serveMetrics))))
	get("/openapi.json", httpcache.Compress(httpcache.Bytes(s.spec, jsonContentType, httpcache.ShortLived)))
	get("/docs", httpcache.Compress(httpcache.Bytes(docsShell(), "text/html; charset=utf-8", httpcache.ShortLived)))
	// The icon sits at the root, so the panel, the docs and a bare tab request
	// all resolve the same file.
	get("/favicon.svg", httpcache.Bytes(faviconSVG, "image/svg+xml", httpcache.Asset))
	r.Handle("/docs-static/*", httpcache.Compress(http.StripPrefix("/docs-static/", docsStatic())))
	// The target depends on the session, so the redirect must not be cached.
	get("/", noStore(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin", http.StatusFound)
	})))

	r.Mount("/admin", admin)

	// A saved feed's address takes no API key; the token in it is the secret.
	// The request log records the feed id, never the token.
	// Only a successful read replaces the no-store (feedResult.write).
	get("/feeds/{token}", httpcache.Compress(noStore(s.requestLog(http.HandlerFunc(s.serveFeed)))))

	r.Route("/v1", func(v chi.Router) {
		v.Use(httpcache.Compress)
		v.Use(noStore)
		v.Use(s.requestLog)
		v.Use(queryGuard)
		v.Use(s.apiKeyAuth)
		v.NotFound(unknownRoute)
		v.MethodNotAllowed(wrongMethod(v))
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

// health reports that the process runs. It does not ask the database, so a
// supervisor that restarts on its failure does not restart for a busy one.
func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "version": version.Version})
}

// ready reports whether the server can do its work, which needs the database.
func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	if err := s.store.Ready(r.Context()); err != nil {
		logging.Errorf(r.Context(), "server: not ready: %v", err)
		writeError(w, http.StatusServiceUnavailable, "the database does not answer")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
