package xapi

import "fmt"

// UserIdentity is the minimal id<->username mapping for a user, without the rest
// of the profile.
type UserIdentity struct {
	ID       string `json:"id"`       // numeric user id (rest_id)
	Username string `json:"username"` // screen_name
}

// XUser is a flat profile record. Callers (a monitor, a CSV export, a DB row)
// do not have to know about x.com's nested GraphQL shapes.
type XUser struct {
	RestID           string     `json:"rest_id"` // numeric user id (stable key; screen_names change)
	ScreenName       string     `json:"screen_name"`
	Name             string     `json:"name"`
	Description      string     `json:"description"`
	FollowersCount   int        `json:"followers_count"`
	FriendsCount     int        `json:"friends_count"` // "following" count
	StatusesCount    int        `json:"statuses_count"`
	FavouritesCount  int        `json:"favourites_count,omitempty"`
	ListedCount      int        `json:"listed_count,omitempty"`
	MediaCount       int        `json:"media_count,omitempty"`
	Verified         bool       `json:"verified"`
	Blue             bool       `json:"blue,omitempty"`
	BlueType         string     `json:"blue_type,omitempty"`
	Protected        bool       `json:"protected,omitempty"`
	CreatedAt        string     `json:"created_at"`
	Location         string     `json:"location"`
	URL              string     `json:"url"`
	ProfileImageURL  string     `json:"profile_image_url,omitempty"`
	ProfileBannerURL string     `json:"profile_banner_url,omitempty"`
	PinnedTweetIDs   []string   `json:"pinned_tweet_ids,omitempty"`
	DescriptionLinks []TextLink `json:"description_links,omitempty"`
	Website          *TextLink  `json:"website,omitempty"` // the link set in the profile, not the x.com profile URL
	// The viewer flags describe the relationship between the account that served
	// the read and this user, so an unpinned read can return another account's
	// values. They are nil when x.com sent no value or the read had no account
	// (guest token).
	ViewerFollowing  *bool `json:"viewer_following,omitempty"`   // relationship_perspectives.following
	ViewerFollowedBy *bool `json:"viewer_followed_by,omitempty"` // relationship_perspectives.followed_by
	ViewerBlocking   *bool `json:"viewer_blocking,omitempty"`    // relationship_perspectives.blocking
	ViewerBlockedBy  *bool `json:"viewer_blocked_by,omitempty"`  // relationship_perspectives.blocked_by
	ViewerMuting     *bool `json:"viewer_muting,omitempty"`      // relationship_perspectives.muting
	ViewerCanDM      *bool `json:"viewer_can_dm,omitempty"`      // dm_permissions.can_dm
	// The professional fields are set only on a professional account. x.com sends
	// a category list; only the first category is kept, because no measured
	// account had more than one.
	ProfessionalType       string `json:"professional_type,omitempty"`        // professional.professional_type: Business or Creator
	ProfessionalCategory   string `json:"professional_category,omitempty"`    // professional.category[0].name
	ProfessionalCategoryID int    `json:"professional_category_id,omitempty"` // professional.category[0].id
	// ParodyCommentaryFanLabel is the label x.com shows on the profile: Parody,
	// Commentary or Fan. x.com sends None for an account without one; that value
	// is left out.
	ParodyCommentaryFanLabel string `json:"parody_commentary_fan_label,omitempty"`
}

// Tweet is a flat post record. Rich fields (media, entities, nested quote/retweet,
// card) are omitempty so a bare post stays compact.
type Tweet struct {
	RestID               string       `json:"rest_id"`
	AuthorID             string       `json:"author_id,omitempty"`
	UserScreenName       string       `json:"user_screen_name"`
	UserName             string       `json:"user_name"`
	CreatedAt            string       `json:"created_at"`
	Text                 string       `json:"text"`
	Lang                 string       `json:"lang"`
	ReplyCount           int          `json:"reply_count"`
	RetweetCount         int          `json:"retweet_count"`
	LikeCount            int          `json:"like_count"`
	QuoteCount           int          `json:"quote_count"`
	ViewCount            int          `json:"view_count"`
	BookmarkCount        int          `json:"bookmark_count,omitempty"`
	IsRetweet            bool         `json:"is_retweet"`
	IsQuote              bool         `json:"is_quote"`
	IsAI                 bool         `json:"is_ai,omitempty"`                  // x.com labels the media as AI-generated
	IsPaidPartnership    bool         `json:"is_paid_partnership,omitempty"`    // x.com shows the "Paid partnership" label
	Promoted             bool         `json:"promoted,omitempty"`               // x.com placed the tweet in a timeline as an ad
	AdvertiserScreenName string       `json:"advertiser_screen_name,omitempty"` // handle of the advertiser of a promoted tweet
	ConversationID       string       `json:"conversation_id,omitempty"`
	InReplyToTweetID     string       `json:"in_reply_to_tweet_id,omitempty"`
	InReplyToUserID      string       `json:"in_reply_to_user_id,omitempty"`
	InReplyToScreenName  string       `json:"in_reply_to_screen_name,omitempty"`
	Source               string       `json:"source,omitempty"`
	Hashtags             []string     `json:"hashtags,omitempty"`
	Cashtags             []string     `json:"cashtags,omitempty"`
	Mentions             []UserRef    `json:"mentions,omitempty"`
	Links                []TextLink   `json:"links,omitempty"`
	Media                *Media       `json:"media,omitempty"`
	Card                 *Card        `json:"card,omitempty"`
	Article              *Article     `json:"article,omitempty"` // long-form Article carried by this tweet
	Place                *Place       `json:"place,omitempty"`
	Coordinates          *Coordinates `json:"coordinates,omitempty"`
	Quoted               *Tweet       `json:"quoted,omitempty"`
	Retweeted            *Tweet       `json:"retweeted,omitempty"`
	CommunityNote        string       `json:"community_note,omitempty"`   // birdwatch_pivot.subtitle.text
	Attribution          *UserRef     `json:"attribution,omitempty"`      // source account of a re-uploaded video
	AttributionLink      string       `json:"attribution_link,omitempty"` // original post path for the attributed video
	URL                  string       `json:"url"`
	// The viewer flags describe the account that served the read, so an unpinned
	// read can return another account's values. They are nil when x.com sent no
	// value or the read had no account (guest token).
	ViewerLiked      *bool `json:"viewer_liked,omitempty"`      // legacy.favorited
	ViewerRetweeted  *bool `json:"viewer_retweeted,omitempty"`  // legacy.retweeted
	ViewerBookmarked *bool `json:"viewer_bookmarked,omitempty"` // legacy.bookmarked
	// PossiblySensitive is x.com's sensitive-content flag (legacy.possibly_sensitive).
	// x.com sends it only on tweets with media or links, so it is nil on a plain
	// text tweet. It describes the tweet, not the account that served the read.
	PossiblySensitive *bool `json:"possibly_sensitive,omitempty"`
	// EditControl is the tweet's edit history and edit window (edit_control).
	EditControl *EditControl `json:"edit_control,omitempty"`
	// ReplySettings says who can reply, as an X API v2 reply_settings value
	// (everyone, mentionedUsers, following, subscribers, verified); a policy
	// with no v2 value keeps x.com's name. Empty when the source carries no
	// reply information (FxTwitter).
	ReplySettings string `json:"reply_settings,omitempty"`
	// Tombstone is the sentence x.com shows in place of a tweet it withholds
	// (deleted, or from an account that limits who sees its posts). Such an item
	// carries only rest_id. Only the reply list of /v1/tweets/{tweetId} holds them.
	Tombstone string `json:"tombstone,omitempty"`
	// CommunityID is the Community the tweet was posted in
	// (community_results.result.id_str). x.com sends only the id, not the name.
	CommunityID string `json:"community_id,omitempty"`
	// GrokTranslation is the Grok translation x.com attaches to the tweet
	// (grok_translated_post_with_availability), into the request's client
	// language (en). x.com sends it only for some source languages.
	GrokTranslation *GrokTranslation `json:"grok_translation,omitempty"`
	// CommunityNoteTranslation is the Grok translation of the shown community
	// note (birdwatch_pivot.note.grok_translated_community_note_with_availability);
	// CommunityNote keeps the note in its own language.
	CommunityNoteTranslation *GrokTranslation `json:"community_note_translation,omitempty"`
}

// GrokTranslation is a machine translation x.com made with Grok. Text keeps
// the t.co links as they appear, as Tweet.Text does.
type GrokTranslation struct {
	Text                string `json:"text"`
	SourceLanguage      string `json:"source_language,omitempty"`
	DestinationLanguage string `json:"destination_language,omitempty"`
}

// TextLink is one URL entity: the expanded target, the display text, and the
// t.co shortener used in the raw text.
type TextLink struct {
	URL    string `json:"url"`            // expanded_url
	Text   string `json:"text,omitempty"` // display_url
	TCoURL string `json:"tco_url,omitempty"`
}

// UserRef is a light user reference used for mentions and reply targets.
type UserRef struct {
	RestID     string `json:"rest_id,omitempty"`
	ScreenName string `json:"screen_name"`
	Name       string `json:"name,omitempty"`
}

// Media groups a tweet's attached media by kind.
type Media struct {
	Photos   []MediaPhoto    `json:"photos,omitempty"`
	Videos   []MediaVideo    `json:"videos,omitempty"`
	Animated []MediaAnimated `json:"animated,omitempty"`
}

// MediaPhoto is one still image. AltText, here and on the other media kinds,
// is the media's alt text as x.com sends it in ext_alt_text; x.com sends the
// key only when the media has alt text, so it is empty otherwise. x.com does
// not let authors add alt text to videos, so MediaVideo.AltText stays empty
// unless x.com starts sending one.
type MediaPhoto struct {
	URL     string     `json:"url"`
	AltText string     `json:"alt_text,omitempty"`
	Tags    []MediaTag `json:"tags,omitempty"`
}

// MediaTag is a user tagged in a photo or video, as x.com stored the tag.
type MediaTag struct {
	UserID     string `json:"user_id"`
	ScreenName string `json:"screen_name,omitempty"`
	Name       string `json:"name,omitempty"`
}

// MediaVideo is one video attached to a tweet. Variants carries every rendition
// x.com offers; URL is a convenience pick from that list, so a client that does
// not want to rank variants itself can play it directly.
type MediaVideo struct {
	ThumbnailURL string         `json:"thumbnail_url,omitempty"`
	DurationMS   int            `json:"duration_ms,omitempty"`
	URL          string         `json:"url,omitempty"`
	Variants     []MediaVariant `json:"variants,omitempty"`
	AltText      string         `json:"alt_text,omitempty"`
	Tags         []MediaTag     `json:"tags,omitempty"`
}

// MediaVariant is one encoded rendition of a video.
type MediaVariant struct {
	ContentType string `json:"content_type,omitempty"`
	Bitrate     int    `json:"bitrate,omitempty"`
	URL         string `json:"url"`
}

// MediaAnimated is one animated GIF (served as a silent video).
type MediaAnimated struct {
	ThumbnailURL string `json:"thumbnail_url,omitempty"`
	VideoURL     string `json:"video_url"`
	AltText      string `json:"alt_text,omitempty"`
}

// Card is a tweet's attached card (summary link preview or poll).
type Card struct {
	Type        string `json:"type"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	URL         string `json:"url,omitempty"`
	Poll        *Poll  `json:"poll,omitempty"`
}

// Poll is a poll card's options and state. CardURI and CardName identify the
// card a vote is sent to; SelectedChoice is the signed-in account's 1-based
// vote, 0 when it has not voted.
type Poll struct {
	Options        []PollOption `json:"options"`
	Finished       bool         `json:"finished"`
	CardURI        string       `json:"card_uri,omitempty"`
	CardName       string       `json:"card_name,omitempty"`
	SelectedChoice int          `json:"selected_choice,omitempty"`
}

// PollOption is one poll choice and its vote count.
type PollOption struct {
	Label string `json:"label"`
	Votes int    `json:"votes"`
}

// Place is a tweet's tagged place.
type Place struct {
	ID          string `json:"id,omitempty"`
	FullName    string `json:"full_name,omitempty"`
	Name        string `json:"name,omitempty"`
	Country     string `json:"country,omitempty"`
	CountryCode string `json:"country_code,omitempty"`
}

// Coordinates is a tweet's geo point.
type Coordinates struct {
	Longitude float64 `json:"longitude"`
	Latitude  float64 `json:"latitude"`
}

// AccountAbout is the flat AboutAccountQuery result: account origin and identity
// metadata that a normal profile does not carry.
type AccountAbout struct {
	ScreenName           string `json:"screen_name"`
	Name                 string `json:"name"`
	CreatedAt            string `json:"created_at,omitempty"`
	BasedIn              string `json:"based_in,omitempty"` // about_profile.account_based_in
	Source               string `json:"source,omitempty"`   // "Connected via ..."
	AffiliateUsername    string `json:"affiliate_username,omitempty"`
	AffiliateLabel       string `json:"affiliate_label,omitempty"`
	UsernameChanges      int    `json:"username_changes,omitempty"`
	LastUsernameChange   string `json:"last_username_change,omitempty"` // ms epoch as string
	IsIdentityVerified   bool   `json:"is_identity_verified,omitempty"`
	VerifiedSince        string `json:"verified_since,omitempty"`
	OverrideVerifiedYear int    `json:"override_verified_year,omitempty"`
	Suspended            bool   `json:"suspended,omitempty"`
}

// userURL builds the profile URL from the screen_name.
func userURL(screenName string) string {
	if screenName == "" {
		return ""
	}
	return "https://x.com/" + screenName
}

// tweetURL builds the status URL, falling back to the /i/status form when the
// author handle is unknown.
func tweetURL(screenName, restID string) string {
	if restID == "" {
		return ""
	}
	if screenName != "" {
		return fmt.Sprintf("https://x.com/%s/status/%s", screenName, restID)
	}
	return "https://x.com/i/status/" + restID
}

// DirectMessage is one message in a DM conversation.
type DirectMessage struct {
	ID             string   `json:"id"`
	ConversationID string   `json:"conversation_id,omitempty"`
	SenderID       string   `json:"sender_id"`
	RecipientID    string   `json:"recipient_id,omitempty"`
	Text           string   `json:"text"`
	CreatedAt      string   `json:"created_at,omitempty"`
	EditCount      int      `json:"edit_count,omitempty"`
	MediaURLs      []string `json:"media_urls,omitempty"`
}

// Conversation is a DM conversation with its loaded messages.
type Conversation struct {
	ID                    string          `json:"id"`
	Type                  string          `json:"type,omitempty"`
	Name                  string          `json:"name,omitempty"`
	AvatarURL             string          `json:"avatar_url,omitempty"`
	Participants          []string        `json:"participants,omitempty"`
	Trusted               bool            `json:"trusted,omitempty"`
	Muted                 bool            `json:"muted,omitempty"`
	NotificationsDisabled bool            `json:"notifications_disabled,omitempty"`
	HasMore               bool            `json:"has_more,omitempty"`
	LastActivityAt        string          `json:"last_activity_at,omitempty"`
	LastMessageID         string          `json:"last_message_id,omitempty"`
	Messages              []DirectMessage `json:"messages,omitempty"`
}

// Inbox is the DM inbox: conversations plus paging/seen markers.
type Inbox struct {
	Conversations            []Conversation `json:"conversations"`
	Cursor                   string         `json:"cursor,omitempty"`
	LastSeenEventID          string         `json:"last_seen_event_id,omitempty"`
	TrustedLastSeenEventID   string         `json:"trusted_last_seen_event_id,omitempty"`
	UntrustedLastSeenEventID string         `json:"untrusted_last_seen_event_id,omitempty"`
}

// Job is an X Jobs posting.
type Job struct {
	ID                 string      `json:"id"`
	Title              string      `json:"title"`
	Description        string      `json:"description,omitempty"`
	Location           string      `json:"location,omitempty"`
	JobFunction        string      `json:"job_function,omitempty"`
	FormattedSalary    string      `json:"formatted_salary,omitempty"`
	SalaryMin          int         `json:"salary_min,omitempty"`
	SalaryMax          int         `json:"salary_max,omitempty"`
	SalaryInterval     int         `json:"salary_interval,omitempty"`
	SalaryCurrencyCode string      `json:"salary_currency_code,omitempty"`
	JobPageURL         string      `json:"job_page_url,omitempty"`
	RedirectURL        string      `json:"redirect_url,omitempty"`
	IsFeatured         bool        `json:"is_featured,omitempty"`
	Company            *JobCompany `json:"company,omitempty"`
	User               *JobUser    `json:"user,omitempty"`
}

// JobCompany is the hiring company on a Job.
type JobCompany struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	Logo string `json:"logo,omitempty"`
}

// JobUser is the poster account on a Job.
type JobUser struct {
	ID           string `json:"id"`
	UserName     string `json:"user_name"`
	FullName     string `json:"full_name,omitempty"`
	ProfileImage string `json:"profile_image,omitempty"`
	IsVerified   bool   `json:"is_verified,omitempty"`
	VerifiedType string `json:"verified_type,omitempty"`
}

// JobLocation is a location suggestion for a job search.
type JobLocation struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// List is a Twitter List's metadata.
type List struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	CreatedAt       string `json:"created_at,omitempty"`
	CreatedBy       string `json:"created_by,omitempty"` // owner's rest_id
	MemberCount     int    `json:"member_count"`
	SubscriberCount int    `json:"subscriber_count"`
	IsFollowing     bool   `json:"is_following"`
	IsMember        bool   `json:"is_member"`
	Private         bool   `json:"private"`
}

// Space is an Audio Space's metadata (AudioSpaceById). Timestamps are ms epoch as
// x.com returns them; ended_at stays a string because x.com sends it as one.
type Space struct {
	ID               string   `json:"id"`
	State            string   `json:"state"`
	Title            string   `json:"title,omitempty"`
	CreatorID        string   `json:"creator_id,omitempty"`
	MediaKey         string   `json:"media_key,omitempty"`
	CreatedAt        int64    `json:"created_at,omitempty"`
	StartedAt        int64    `json:"started_at,omitempty"`
	EndedAt          string   `json:"ended_at,omitempty"`
	LiveListeners    int      `json:"live_listeners,omitempty"`
	AdminScreenNames []string `json:"admin_screen_names,omitempty"`
}

// LiveSpace is a currently-live audio Space surfaced in the account's network
// (fleetline). It is a lighter shape than Space, taken from the live-content feed.
type LiveSpace struct {
	ID                 string   `json:"id"`
	BroadcastID        string   `json:"broadcast_id,omitempty"`
	Title              string   `json:"title,omitempty"`
	State              string   `json:"state"`
	MediaKey           string   `json:"media_key,omitempty"`
	CreatorUserID      string   `json:"creator_user_id,omitempty"` // numeric twitter user id
	Language           string   `json:"language,omitempty"`
	TotalLiveListeners int      `json:"total_live_listeners,omitempty"`
	TotalParticipating int      `json:"total_participating,omitempty"`
	StartedAt          string   `json:"started_at,omitempty"` // ISO 8601 (upstream "start")
	AdminUserIDs       []string `json:"admin_user_ids,omitempty"`
}

// Broadcast is a live video Broadcast (BroadcastQuery), a separate surface from
// an audio Space. Timestamps are ms epoch as x.com returns them; the title comes
// from the upstream "status" field.
type Broadcast struct {
	ID                 string `json:"id"`
	Title              string `json:"title,omitempty"`
	State              string `json:"state,omitempty"`
	ThumbnailURL       string `json:"thumbnail_url,omitempty"`
	MediaKey           string `json:"media_key,omitempty"`
	TotalWatched       int    `json:"total_watched,omitempty"`
	StartTime          int64  `json:"start_time,omitempty"`
	EndTime            int64  `json:"end_time,omitempty"`
	ReplayStart        int64  `json:"replay_start,omitempty"`
	AvailableForReplay bool   `json:"available_for_replay,omitempty"`
	Broadcaster        *XUser `json:"broadcaster,omitempty"`
}

// CommunityNoteEntry is one community note written on a tweet
// (BirdwatchFetchNotes). Tweet.CommunityNote holds only the note x.com already
// displays; this carries the proposed ones too, each with its rating status.
type CommunityNoteEntry struct {
	RestID             string     `json:"rest_id"`
	Text               string     `json:"text,omitempty"`
	Classification     string     `json:"classification,omitempty"` // MisinformedOrPotentiallyMisleading | NotMisleading
	Tags               []string   `json:"tags,omitempty"`           // misleading_tags or not_misleading_tags
	RatingStatus       string     `json:"rating_status,omitempty"`  // e.g. NeedsMoreRatings
	DecidedBy          string     `json:"decided_by,omitempty"`     // the scoring model that decided it
	TrustworthySources bool       `json:"trustworthy_sources,omitempty"`
	IsMediaNote        bool       `json:"is_media_note,omitempty"`
	Language           string     `json:"language,omitempty"`
	CreatedAt          int64      `json:"created_at,omitempty"`   // ms epoch
	AuthorAlias        string     `json:"author_alias,omitempty"` // birdwatch aliases are pseudonymous
	Sources            []TextLink `json:"sources,omitempty"`      // links cited in the note text
	TweetID            string     `json:"tweet_id,omitempty"`     // the tweet the note is written on, where x.com sends it
}

// NoteContributor is a Community Notes contributor's public profile
// (BirdwatchFetchBirdwatchProfile), looked up by pseudonymous alias.
type NoteContributor struct {
	Alias            string           `json:"alias"`
	HasNotes         bool             `json:"has_notes"`
	IsAPIContributor bool             `json:"is_api_contributor"`
	DeletedNotes     int64            `json:"deleted_notes_count"`
	Notes            NoteCounts       `json:"notes_count"`
	Ratings          NoteRatingCounts `json:"ratings_count"`
}

// NoteCounts counts a contributor's notes by their current rating status.
type NoteCounts struct {
	AwaitingMoreRatings int64 `json:"awaiting_more_ratings"`
	RatedHelpful        int64 `json:"currently_rated_helpful"`
	RatedNotHelpful     int64 `json:"currently_rated_not_helpful"`
	LastUpdatedAt       int64 `json:"last_updated_at,omitempty"` // ms epoch
}

// NoteRatingCounts counts a contributor's ratings of other notes. Successful
// ratings matched the note's final status; unsuccessful ones did not.
type NoteRatingCounts struct {
	AwaitingMoreRatings int64             `json:"awaiting_more_ratings"`
	RatedAfterDecision  int64             `json:"rated_after_decision"`
	Successful          NoteRatingOutcome `json:"successful"`
	Unsuccessful        NoteRatingOutcome `json:"unsuccessful"`
	LastUpdatedAt       int64             `json:"last_updated_at,omitempty"` // ms epoch
}

// NoteRatingOutcome splits a group of ratings by the verdict the rater gave.
type NoteRatingOutcome struct {
	Helpful    int64 `json:"helpful_count"`
	NotHelpful int64 `json:"not_helpful_count"`
	Total      int64 `json:"total"`
}

// NotesPublicData lists the download links of the latest Community Notes public
// data files (BirdwatchFetchPublicData). Each file set is a list of zip URLs.
type NotesPublicData struct {
	Notes             NotesDataFiles `json:"notes"`
	Ratings           NotesDataFiles `json:"ratings"`
	NoteStatusHistory NotesDataFiles `json:"note_status_history"`
	UserEnrollment    NotesDataFiles `json:"user_enrollment"`
}

// NotesDataFiles is one public data file set: when x.com built it and its
// zip URLs, sorted by name.
type NotesDataFiles struct {
	CreatedAt int64    `json:"created_at,omitempty"` // ms epoch
	URLs      []string `json:"urls"`
}

// CommunityNotes is every note BirdwatchFetchNotes returns for one tweet, split
// the way x.com groups them: by whether the note's author judged the tweet
// misleading.
type CommunityNotes struct {
	TweetID       string               `json:"tweet_id"`
	Misleading    []CommunityNoteEntry `json:"misleading,omitempty"`
	NotMisleading []CommunityNoteEntry `json:"not_misleading,omitempty"`
	CanWriteNote  bool                 `json:"can_write_note"`
}

// Article is one long-form Article (X Articles). Text is the plain-text body
// flattened from the article's content blocks.
type Article struct {
	RestID           string `json:"rest_id"`
	Title            string `json:"title"`
	PreviewText      string `json:"preview_text,omitempty"`
	Text             string `json:"text,omitempty"`
	CoverImageURL    string `json:"cover_image_url,omitempty"`
	Lifecycle        string `json:"lifecycle,omitempty"` // Published or Draft
	CreatedAt        int64  `json:"created_at,omitempty"`
	FirstPublishedAt int64  `json:"first_published_at,omitempty"`
	ModifiedAt       int64  `json:"modified_at,omitempty"`
	TweetID          string `json:"tweet_id,omitempty"` // the announcement tweet, if any
	AuthorID         string `json:"author_id,omitempty"`
	AuthorScreenName string `json:"author_screen_name,omitempty"`
}

// Hashflag is one active hashflag (hashmoji): a hashtag mapped to an emoji image
// for a time window. The field names match x.com's hashflags.json response.
type Hashflag struct {
	Hashtag             string `json:"hashtag"`
	StartingTimestampMs int64  `json:"starting_timestamp_ms"`
	EndingTimestampMs   int64  `json:"ending_timestamp_ms"`
	AssetURL            string `json:"asset_url"`
	IsHashfettiEnabled  bool   `json:"is_hashfetti_enabled"`
}

// Trend is one trending topic from the explore timeline (ExploreSidebar): its
// display name, its context line, and the search query x.com issues for it.
type Trend struct {
	Name                 string `json:"name"`
	Description          string `json:"description,omitempty"`      // promoted trend tagline
	DomainContext        string `json:"domain_context,omitempty"`   // e.g. "Trending in Wonderland"
	MetaDescription      string `json:"meta_description,omitempty"` // e.g. "Promoted by acmebrand"
	Query                string `json:"query,omitempty"`            // exact search term
	SocialContext        string `json:"social_context,omitempty"`   // e.g. "11 hours ago · News · 2.1K posts"
	Promoted             bool   `json:"promoted,omitempty"`
	IsAITrend            bool   `json:"is_ai_trend,omitempty"`            // AI-summarized "Today's News" story
	TrendID              string `json:"trend_id,omitempty"`               // AI story id for /v1/trends/ai/{trendId}
	AdvertiserScreenName string `json:"advertiser_screen_name,omitempty"` // promoter handle
}

// AITrend is one AI "Today's News" story (AiTrendByRestId): x.com's
// AI-written summary of the posts about one event. The timeline ids name the
// story's Top and Latest post timelines (GenericTimelineById).
type AITrend struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	Summary          string   `json:"summary"`
	Topics           []string `json:"topics,omitempty"`
	LastUpdatedAt    string   `json:"last_updated_at,omitempty"` // RFC3339
	Disclaimer       string   `json:"disclaimer,omitempty"`
	TopTimelineID    string   `json:"top_timeline_id,omitempty"`
	LatestTimelineID string   `json:"latest_timeline_id,omitempty"`
}

// AIStory is one story of a "Today's News" topic (useStoryTopicQuery). Its
// trend_id opens the story at /v1/trends/ai/{trendId}.
type AIStory struct {
	TrendID   string `json:"trend_id"`
	Name      string `json:"name"`
	Hook      string `json:"hook,omitempty"`     // one-sentence teaser
	Category  string `json:"category,omitempty"` // e.g. News, Sports, Entertainment, Other
	CreatedAt string `json:"created_at,omitempty"`
	PostCount int64  `json:"post_count"`
}

// AccountAnalytics is the authenticated account's analytics overview (the
// /i/account_analytics daily overview). It is account-scoped: every number
// belongs to the account whose cookies make the call. Engagement counts are
// summed over each reporting window from the daily series.
type AccountAnalytics struct {
	Followers               int             `json:"followers"`
	VerifiedFollowers       int             `json:"verified_followers"`
	ActiveFollowers         int             `json:"active_followers"`
	ActiveVerifiedFollowers int             `json:"active_verified_followers"`
	Current                 AnalyticsPeriod `json:"current"`
	Previous                AnalyticsPeriod `json:"previous"`
}

// AnalyticsPeriod aggregates one reporting window: engagement totals keyed by
// engagement type (e.g. "Displayed", "Fav", "Reply") plus the follow and
// unfollow tallies for the window.
type AnalyticsPeriod struct {
	Engagements map[string]int64 `json:"engagements"`
	Follows     int64            `json:"follows"`
	Unfollows   int64            `json:"unfollows"`
}

// LiveStreamSource is the playback source of a Space's live audio/video stream.
type LiveStreamSource struct {
	Location              string `json:"location,omitempty"`
	NoRedirectPlaybackURL string `json:"no_redirect_playback_url,omitempty"`
	Status                string `json:"status,omitempty"`
	StreamType            string `json:"stream_type,omitempty"`
}

// LiveStreamStatus is a Space's live stream status, resolved from its media key.
type LiveStreamStatus struct {
	Source             *LiveStreamSource `json:"source,omitempty"`
	SessionID          string            `json:"session_id,omitempty"`
	ChatToken          string            `json:"chat_token,omitempty"`
	LifecycleToken     string            `json:"lifecycle_token,omitempty"`
	ShareURL           string            `json:"share_url,omitempty"`
	ChatPermissionType string            `json:"chat_permission_type,omitempty"`
	MediaKey           string            `json:"media_key,omitempty"`
}

// Translation is a tweet's machine translation as the web client's "Translate
// post" link returns it.
type Translation struct {
	TweetID             string `json:"tweet_id"`
	SourceLanguage      string `json:"source_language"`
	DestinationLanguage string `json:"destination_language"`
	TranslationSource   string `json:"translation_source"`
	Text                string `json:"text"`
}
