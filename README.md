# x-rest-api

Read/write HTTP REST API over x.com (Twitter)'s private GraphQL surface, in Go,
with an htmx admin panel. Multi-account cookie rotation, API-key
management, and full request logging. Everything shares one port: `/v1` is the
API and `/admin` is the panel.

Only the listen port and the SQLite path come from the environment. Every other setting (accounts,
API keys, proxy, writes, retention) lives in SQLite and is managed from `/admin`.

Upstream requests are replayed with [`tls-client`](https://github.com/bogdanfinn/tls-client) impersonating Chrome, so the TLS/HTTP2 fingerprint matches a browser. API, guest and page requests also send Chrome's headers in Chrome's order: the `sec-ch-ua` client hints built from the User-Agent's Chrome version and OS, and the `sec-fetch-*` metadata. The `x-client-transaction-id` header is generated at runtime, so `search` works without a captured token.

Documentation, in English and Turkish, with the full `/v1` API reference:
https://xapi.hermestech.uk

## Quick start

```bash
make build
PORT=8430 ./bin/x-rest-api
```

Then open `http://localhost:8430/admin`:

1. First visit shows a setup wizard: create the admin account.
2. Add one or more X.com accounts (the `auth_token` and `ct0` cookies from
   DevTools -> Application -> Cookies -> x.com). x.com refuses a user name and
   password sign-in from the server, so accounts are added by their cookies.
3. Create an API key (optionally with write permission and a bound account).
4. Call the API with `Authorization: Bearer <key>`.

## Environment

| Key       | Default              | Purpose                                                 |
|-----------|----------------------|---------------------------------------------------------|
| `PORT`    | `8430`               | listen port (binds `0.0.0.0`)                           |
| `DB_PATH` | `data/x-rest-api.db` | SQLite file (holds plaintext cookies/keys; kept `0600`) |

## Account selection

- **Reads rotate.** A read hits the next enabled account round-robin; an account
  that returns 429/404, or whose `x-rate-limit-remaining` falls to the reserve
  below, is locked
  **for that operation only** until its `x-rate-limit-reset` and skipped
  (failover). x.com rate-limits each GraphQL op separately, so an account cooling
  down on `search` still serves timelines. An account x.com cannot be reached
  through (its proxy is down, the connection is refused or times out) is locked
  on that operation for 5 minutes and the read moves to the next account; a read
  pinned with `X-Account` gets 502 instead. Active per-op locks show in `/admin`.
- **Rate-limit reserve.** Rotation leaves part of each op's limit unused, so the
  account owner can still use x.com: once `x-rate-limit-remaining` falls to
  `rate_limit_reserve_pct` percent of `x-rate-limit-limit` (Settings, default 10,
  rounded up), the account is skipped on that op until `x-rate-limit-reset`. With
  10, an op with limit 50 stops at 5 left and one with limit 300 at 30 left; 0
  uses the whole limit. Reads pinned with `X-Account` and account-scoped reads
  still go through.
- **`X-Account: <label>`** pins any read to one account instead of rotating. The
  label is the account's x.com handle without the `@`; `/admin` reads it from the
  cookies when the account is added and refreshes it on every account test.
- **Account-scoped reads** (marked "account-scoped" in the tables below, such as
  `/v1/home`, `/v1/bookmarks`, DMs and `/v1/account/me`) read the logged-in
  account's own data, so they never rotate and need a specific account. The
  server takes `X-Account` first, then the account the API key is bound to;
  with neither it answers 400. A key bound to an account needs no header.
- **Bans auto-disable.** When x.com reports bad/expired cookies or access denied
  (error code 32/326, or 88 with budget left, or 403 "OK"), the account is turned
  off (`enabled=0`) with the reason shown in `/admin`; re-enable it after fixing
  the cookies. A suspended account (error code 64) is turned off the same way,
  with a reason that starts with "suspended by x.com". The account test in
  `/admin` also reads x.com's suspended flag (`account/verify_credentials.json`),
  so a suspended account is caught before a request fails. A stale-features error
  (code 336) triggers a queryId refresh.
- **Daily cap.** A per-account request cap (`daily_request_limit` in Settings,
  0 = unlimited) benches an account for the rest of the UTC day once it serves
  that many reads, spreading load and lowering the flag risk.
- **Writes never rotate.** A write acts as one identity, so it picks its account
  the same way (`X-Account`, else the key's bound account) and returns 400
  without one. Writes also need `enable_writes` on in Settings and a key with
  write permission.

## Endpoints

All reads are `GET`. `count` defaults to 40 (max 200); each page asks x.com for 100
items and comes back whole, so a reply can hold more items than `count` (up to
about 100 at a lower `count`). Success is `{"data": ...}`;
failure is `{"error": {"message": ...}}`. Every `/v1` route needs the Bearer key;
`/health` is open.

| Endpoint                                     | Description                                                                       |
|----------------------------------------------|-----------------------------------------------------------------------------------|
| `/health`                                    | liveness (no auth)                                                                |
| `/openapi.json`                              | OpenAPI 3.0.3 schema, auto-generated from the route table (no auth)               |
| `/docs`                                      | Swagger UI over `/openapi.json`, vendored (no auth)                               |
| `/v1/users/{handle}`                         | profile (numeric `{handle}` uses UserByRestId)                                    |
| `/v1/users/{handle}/id`                      | resolve one handle or numeric id to `{id, username}`                              |
| `/v1/users/{handle}/tweets`                  | a user's posts                                                                    |
| `/v1/users/{handle}/tweets/syndication`      | up to about 100 posts x.com picked for its embedded profile timeline, no account used; not the newest, one page, long posts cut, 30 reads per 15 minutes per IP |
| `/v1/users/{handle}/replies`                 | posts + replies                                                                   |
| `/v1/users/{handle}/replies-only`            | replies only (no standalone posts)                                                |
| `/v1/users/{handle}/reposts`                 | a user's reposts                                                                  |
| `/v1/users/{handle}/posts-only`              | a user's own posts without reposts; `?sort=popular` for most-liked first          |
| `/v1/users/{handle}/media`                   | media posts                                                                       |
| `/v1/users/{handle}/highlights`              | highlights                                                                        |
| `/v1/users/{handle}/article-tweets`          | posts that carry a user's long-form Articles (the profile's Articles tab)         |
| `/v1/users/{handle}/likes`                   | a user's liked tweets                                                             |
| `/v1/users/{handle}/mentions`                | tweets mentioning a user                                                          |
| `/v1/users/{handle}/articles`                | your own long-form Articles; `?lifecycle=Published\|Draft` (account-scoped)       |
| `/v1/users/{handle}/followers`               | followers                                                                         |
| `/v1/users/{handle}/following`               | following                                                                         |
| `/v1/users/{handle}/verified-followers`      | verified (blue) followers                                                         |
| `/v1/users/{handle}/followers-you-know`      | followers that your account follows (account-scoped)                              |
| `/v1/users/{handle}/subscriptions`           | creators the user subscribes to                                                   |
| `/v1/users/{handle}/lists`                   | lists a user owns                                                                 |
| `/v1/users/{handle}/lists/memberships`       | lists a user is a member of (`is_member` there does not describe this user)       |
| `/v1/users/{handle}/about`                   | account origin, username history, identity verification                           |
| `/v1/users/{handle}/xchat`                   | whether the user has set up XChat (public key count, no key material) and the chat permissions x.com shows the reading account |
| `/v1/users/{handle}/translation?lang=`       | Grok's translation of the profile description into `lang` (default English)       |
| `/v1/users/{handle}/rss`                     | a user's posts as an RSS 2.0 feed                                                 |
| `/v1/users/by?ids=` / `?handles=`            | batch profile lookup by numeric id or handle (max 100)                            |
| `/v1/users/resolve?ids=` / `?handles=`       | bulk `{id, username}`: `ids` maps to usernames, `handles` maps to ids (max 100)   |
| `/v1/users/latest?ids=` / `?handles=`        | most recent tweet of each user (one per user, max 100)                            |
| `/v1/tweets/{id}`                            | focal tweet + reply thread; 404 when the tweet is deleted or withheld (a withheld tweet gives x.com's sentence as the message) |
| `/v1/tweets/{id}/result`                     | single tweet, no thread                                                           |
| `/v1/tweets/{id}/thread`                     | the author's self-thread the tweet belongs to, root first; 404 like `/v1/tweets/{id}` |
| `/v1/tweets/{id}/replies`                    | direct replies; `?sort=relevance\|recency\|likes`; 404 like `/v1/tweets/{id}` |
| `/v1/tweets/{id}/history`                    | edit history (raw GQL)                                                            |
| `/v1/tweets/{id}/translation?lang=&source=`  | the tweet's machine translation into `lang` (for example `de`; default English); `source=google` (default) or `grok` |
| `/v1/tweets/{id}/note-translation`           | Grok's English translation of the community note the tweet shows; 404 without one |
| `/v1/tweets/{id}/retweeters`                 | who reposted                                                                      |
| `/v1/tweets/{id}/likers`                     | who liked                                                                         |
| `/v1/tweets/{id}/quotes`                     | tweets quoting a tweet                                                            |
| `/v1/tweets/{id}/hidden`                     | hidden replies under a tweet                                                      |
| `/v1/tweets/{id}/notes`                      | community notes on a tweet, including proposals awaiting ratings                   |
| `/v1/tweets/{id}/oembed?theme=&lang=&maxwidth=&align=&dnt=&hide_media=&hide_thread=&omit_script=` | x.com's oEmbed embed HTML for a tweet, no account used; a bad option value is 400, an id with no tweet 404 |
| `/v1/community-notes/{id}`                   | one community note with the id of the tweet it is on; 404 for an unknown note id  |
| `/v1/community-notes/contributors/{alias}`   | a note contributor's profile and note/rating counts (alias is case-sensitive); 404 for an unknown alias |
| `/v1/community-notes/contributors/{alias}/notes` | notes a contributor wrote; empty when they wrote none, 404 for an unknown alias |
| `/v1/community-notes/timeline`               | tweets on the Community Notes home page (recent tweets with a note rated helpful) |
| `/v1/community-notes/public-data`            | download links of the latest Community Notes public data files                    |
| `/v1/tweets/by?ids=`                         | batch tweet lookup (comma-separated numeric ids, max 100)                         |
| `/v1/search?q=&product=Latest`               | keyword/filter search (tweets)                                                    |
| `/v1/search/people?q=`                       | keyword/filter search (users)                                                     |
| `/v1/search/rss?q=`                          | search results as an RSS 2.0 feed                                                 |
| `/v1/search/community-posts?q=&product=Latest` | posts of every Community (`Top` or `Latest`); a query with no search term is 400 |
| `/v1/lists/{id}`                             | list metadata (parsed; `?raw=true` for GQL)                                       |
| `/v1/lists/by-slug?owner=&slug=`             | list metadata by owner handle + slug                                              |
| `/v1/lists/{id}/tweets`                      | list timeline                                                                     |
| `/v1/lists/{id}/rss`                         | list timeline as an RSS 2.0 feed                                                  |
| `/v1/lists/{id}/members`                     | list members                                                                      |
| `/v1/lists/{id}/subscribers`                 | list subscribers                                                                  |
| `/v1/spaces/live`                            | live Spaces from your network (account-scoped)                                    |
| `/v1/spaces/{id}`                            | Space info by id (raw GQL)                                                        |
| `/v1/spaces/{id}/stream`                     | a Space's live stream status (playback source, share url)                         |
| `/v1/broadcasts/{id}`                        | live video Broadcast metadata (separate surface from a Space)                      |
| `/v1/broadcasts/{id}/stream`                 | a Broadcast's live stream status (playback source, share url)                      |
| `/v1/hashflags`                              | active hashflag emojis (hashmojis)                                                |
| `/v1/notifications`                          | notifications timeline (raw GQL, account-scoped)                                  |
| `/v1/bookmarks/folders`                      | bookmark folders (raw GQL, account-scoped)                                        |
| `/v1/bookmarks/folders/{id}`                 | tweets in a bookmark folder (account-scoped)                                      |
| `/v1/communities/search?q=`                  | search communities by keyword (raw GQL)                                           |
| `/v1/communities/{id}`                       | community details: counts, policies, rules, creator, admin; 404 if unknown        |
| `/v1/communities/{id}/tweets`                | community timeline                                                                |
| `/v1/communities/{id}/media`                 | community media-only timeline                                                     |
| `/v1/communities/{id}/hashtag/{tag}`         | community timeline filtered to one hashtag (send the tag without `#`)             |
| `/v1/communities/{id}/members`               | community members                                                                 |
| `/v1/communities/{id}/moderators`            | community moderators                                                              |
| `/v1/trends?category=trending`               | trends (raw GQL); `trending\|news\|sport\|entertainment`                          |
| `/v1/trends/sidebar`                         | personalized "What's happening" trends (ExploreSidebar)                           |
| `/v1/trends/place/{woeid}?exclude=hashtags`  | trends of one place by WOEID (`1` is worldwide); 404 if x.com has none            |
| `/v1/trends/locations`                       | every place x.com keeps trends for, with its WOEID                                |
| `/v1/trends/locations/closest?lat=&long=`    | the trend place closest to the coordinates                                        |
| `/v1/explore`                                | Explore "For You" trends, incl. AI news stories (ExplorePage) with `trend_id`     |
| `/v1/trends/ai/{id}`                         | AI news story by `trend_id`: title, summary, topics, timeline ids; 404 if unknown |
| `/v1/trends/ai/{id}/posts?tab=top`           | posts of an AI news story; `top\|latest`                                          |
| `/v1/trends/stories?topic=Top Stories`       | "Today's News" stories of a topic (`Top Stories`, `For You`, `News`, `Sports`)    |
| `/v1/topics/{id}`                            | a topic's name, description and icon by numeric id (TopicByRestId)                |
| `/v1/bookmarks`                              | bookmarks (account-scoped)                                                        |
| `/v1/home`                                   | home feed; `?chronological=true` for the Following (latest) feed (account-scoped) |
| `/v1/users/{handle}/affiliates`              | a user's business-profile affiliates                                              |
| `/v1/suggestions?creator_only=`              | who-to-follow recommendations (account-scoped)                                    |
| `/v1/blocks`                                 | blocked accounts (account-scoped)                                                 |
| `/v1/mutes`                                  | muted accounts (account-scoped)                                                   |
| `/v1/follow-requests/incoming?cursor=`       | users waiting for the account to accept their follow request, up to 100 per page (account-scoped) |
| `/v1/follow-requests/outgoing?cursor=`       | protected users the account asked to follow, up to 100 per page (account-scoped)  |
| `/v1/account/me`                             | your own profile (account-scoped)                                                 |
| `/v1/lists`                                  | your own lists (account-scoped)                                                   |
| `/v1/drafts`                                 | your saved draft tweets (raw GQL, account-scoped)                                 |
| `/v1/analytics?from_time=&to_time=&metrics=` | account analytics overview (raw, account-scoped)                                  |
| `/v1/analytics/overview`                     | typed account analytics (followers, engagements, follows; account-scoped)        |
| `/v1/jobs/search?keyword=&location=`         | search X Jobs                                                                     |
| `/v1/jobs/{id}`                              | job details                                                                       |
| `/v1/jobs/locations?query=`                  | job location suggestions                                                          |
| `/v1/dm/inbox`                               | direct message inbox (account-scoped)                                             |
| `/v1/dm/conversations/{id}`                  | a DM conversation (account-scoped)                                                |
| `/v1/calls?from=&to=`                        | your X Calls calendar between two unix times on a whole minute (default: now to 30 days on), one entry per occurrence of a repeating event; x.com adds its holiday calendar (account-scoped) |
| `/v1/users/{handle}/calls?from=&to=`         | the busy times a user's X Calls calendar shows your account: times and state only, no titles (account-scoped) |
| `/v1/calls/people?q=&count=`                 | accounts the X Calls app offers to invite, 1 to 50 (default 8; account-scoped)    |
| `/v1/calls/calendars`                        | Google and Outlook calendars linked to your X Calls calendar (account-scoped)     |

Every list read accepts `?cursor=<c>` for manual paging (the response then carries
a top-level `next_cursor`), `?raw=true` to return the unparsed GraphQL response
instead of the flat model (the API reference lists `raw` on each route that
takes it; a raw reply has no `next_cursor`, so take the next cursor from x.com's
reply: the `Bottom` cursor entry on timelines, `slice_info.next_cursor` on slice
lists such as community members; when x.com reports an error and returns no
data, the answer is 403 for a permission error and 502 otherwise), and `?format=csv` to return CSV instead of JSON (the
next cursor then comes back in the `X-Next-Cursor` header). Parsed tweets/users
include media (every video variant, plus a `url` picking the best one, and an
`alt_text` on a photo or GIF when x.com sends alt text for it; x.com does not
allow alt text on videos; `tags` lists the users tagged in a photo or video,
each as `user_id`, `screen_name` and `name`), entities
(hashtags/cashtags/mentions/links), nested quote/retweet, cards/polls,
conversation/reply ids, an `is_ai` flag when x.com labels the media as
AI-generated, an `is_paid_partnership` flag when x.com shows the "Paid
partnership" label, a `promoted` flag with the `advertiser_screen_name` when
x.com placed the tweet in a timeline as an ad, `viewer_liked`,
`viewer_retweeted` and `viewer_bookmarked` for the account that served the read
(pin one with `X-Account`; absent on guest-token reads), `possibly_sensitive`
when x.com marks the tweet as possibly sensitive (x.com sends it only on tweets
with media or links), `edit_control` (`edit_tweet_ids` oldest first,
`editable_until`, `edits_remaining`, `is_edit_eligible`), `reply_settings` with
the X API v2 value of who can reply (`everyone`, `mentionedUsers`, `following`,
`subscribers` or `verified`; a policy with no v2 value keeps x.com's name;
absent when the tweet came from the FxTwitter fallback), `tombstone` with the
sentence x.com shows in place of a deleted or protected tweet (only in the reply
list of `/v1/tweets/{id}`; such an item carries only `rest_id`), `community_id`
with the Community the tweet was posted in when x.com sends it (x.com sends only
the id), `grok_translation` and `community_note_translation` with the English
Grok translation x.com attaches to some non-English tweets and to their shown
community note, and richer profile fields. Parsed users carry
`viewer_following`, `viewer_followed_by`, `viewer_blocking`, `viewer_blocked_by`,
`viewer_muting` and `viewer_can_dm` for the account that served the read (pin
one with `X-Account`; absent on guest-token reads). A professional account adds
`professional_type` (`Business` or `Creator`), `professional_category` and
`professional_category_id`; x.com sends a category list, and only its first entry
is kept. `parody_commentary_fan_label` is the profile label `Parody`,
`Commentary` or `Fan`, left out for an account without one. Endpoints marked "raw GQL" have
no flat model and always return the raw response.

Any endpoint that takes a `{handle}` also accepts a numeric id, an `@handle`, or a
profile URL (`x.com/<handle>`, `x.com/i/user/<id>`).

### Search filters

`/v1/search` and `/v1/search/people` build x.com's `rawQuery` from structured
params, so you do not have to write operators by hand. Pass `q` (kept verbatim)
and/or any of: `from`, `to`, `mention`, `all_words`, `any_words`, `exact_phrases`,
`exclude_words`, `hashtags`, `exclude_hashtags` (comma-separated); `lang`,
`tweet_type` (`originals_only`/`replies_only`/…); the booleans `verified`,
`blue_verified`, `has_images`, `has_videos`, `has_links`, `has_mentions`,
`has_hashtags`; the integers `min_faves` (alias `min_likes`), `min_replies`,
`min_retweets`; `since`/`until` (YYYY-MM-DD); geo `place`/`geocode`/`near`+`within`;
`list` (list id), `quoted_tweet_id`, `since_id`, `max_id`. Operators you already put
in `q` are never duplicated.

```bash
curl -H "Authorization: Bearer $KEY" \
  "http://localhost:8430/v1/search?from=example_user&min_faves=500&has_links=true&since=2024-01-01"
```

Writes (need `enable_writes` on in Settings AND a key with write permission AND a
specific account):

| Endpoint                                  | Body                                                                             | Description                                                       |
|-------------------------------------------|----------------------------------------------------------------------------------|-------------------------------------------------------------------|
| `POST /v1/tweets`                         | `{"text": "...", "reply_to": "<id>", "quote_of": "<id>", "media_ids": ["<id>"], "tagged_users": ["<user id>"], "reply_settings": "following", "poll": {"choices": ["yes", "no"], "duration_minutes": 1440}, "community_id": "<id>", "broadcast": false}` | post a tweet, reply, or quote; `tagged_users` tags up to 10 distinct users, by numeric id, in every attached photo or video (400 without `media_ids`); x.com drops a user who does not allow tags without an error, so the reply's media `tags` list the users x.com kept; `reply_settings` limits who can reply (`everyone`, the default, `following`, `mentionedUsers`, `verified`, `subscribers` or `MyNetwork`); `poll` attaches a text poll with 2 to 4 non-blank choices of at most 25 characters and `duration_minutes` from 5 to 10080 (default 1440), needs `text` and cannot go with `media_ids` or `quote_of`; `community_id` posts in a community the account belongs to (403 otherwise, 404 for an unknown community) and cannot go with `reply_settings`; `broadcast` needs `community_id` and also shows the tweet to the account's followers |
| `POST /v1/notes`                          | `{"text": "...", "reply_to": "<id>"}`                                            | post a long-form (note) tweet or reply (requires X Premium)       |
| `POST /v1/community-notes`                | `{"tweet_id": "<id>", "classification": "MisinformedOrPotentiallyMisleading", "tags": ["FactualError"], "text": "...", "trustworthy_sources": true}` | write a Community Note (403 when x.com refuses the account the write); `text` is at most 280 characters, a link counts as one |
| `DELETE /v1/community-notes/{id}`         | none                                                                             | delete a Community Note you wrote                                 |
| `POST /v1/community-notes/{id}/rating`    | `{"tweet_id": "<id>", "helpfulness": "Helpful", "helpful_tags": ["Clear"], "not_helpful_tags": []}` | rate a Community Note (403 when x.com refuses the account the write) |
| `DELETE /v1/community-notes/{id}/rating`  | none                                                                             | delete your rating of a Community Note                            |
| `POST /v1/media`                          | multipart field `file`, optional field `alt_text`                                | upload media, returns `media_id` for `media_ids`; `alt_text` sets the alt text under the rules below |
| `POST /v1/media/{id}/alt-text`            | `{"text": "..."}`                                                                | set the alt text of media you uploaded, before a tweet attaches it (after that x.com answers 200 but the tweet keeps its alt text); `text` is at most 1000 UTF-16 code units (a character outside the Basic Multilingual Plane, such as most emoji, counts as 2) and must not be blank |
| `DELETE /v1/tweets/{id}`                  | none                                                                             | delete a tweet                                                    |
| `POST /v1/tweets/{id}/like`               | none                                                                             | like a tweet                                                      |
| `POST /v1/tweets/{id}/unlike`             | none                                                                             | remove a like                                                     |
| `POST /v1/tweets/{id}/vote`               | `{"choice": 2}`                                                                  | vote in the tweet's poll; `choice` is the 1-based option number   |
| `POST /v1/tweets/{id}/retweet`            | none                                                                             | repost a tweet                                                    |
| `DELETE /v1/tweets/{id}/retweet`          | none                                                                             | remove a repost                                                   |
| `POST /v1/tweets/{id}/bookmark`           | none                                                                             | bookmark a tweet                                                  |
| `DELETE /v1/tweets/{id}/bookmark`         | none                                                                             | remove a bookmark                                                 |
| `POST /v1/bookmarks/folders`              | `{"name": "..."}`                                                                | create a bookmark folder (X Premium; 403 for an account without folders); `name` is trimmed, at most 25 UTF-16 code units and not blank |
| `PATCH /v1/bookmarks/folders/{id}`        | `{"name": "..."}`                                                                | rename a bookmark folder; `name` follows the rules above          |
| `DELETE /v1/bookmarks/folders/{id}`       | none                                                                             | delete a bookmark folder; its tweets stay bookmarked              |
| `POST /v1/bookmarks/folders/{id}/tweets/{tweetId}` | none                                                                    | put a tweet in a bookmark folder                                  |
| `DELETE /v1/bookmarks/folders/{id}/tweets/{tweetId}` | none                                                                  | take a tweet out of a bookmark folder                             |
| `POST /v1/tweets/{id}/pin`                | none                                                                             | pin one of your tweets to your profile                            |
| `DELETE /v1/tweets/{id}/pin`              | none                                                                             | unpin a tweet from your profile                                   |
| `PUT /v1/tweets/{id}/reply-settings`      | `{"reply_settings": "mentionedUsers"}`                                           | change who can reply to one of your tweets: `everyone`, `following`, `mentionedUsers`, `verified`, `subscribers` or `MyNetwork`, the `reply_settings` values tweet reads show (another account's tweet is 403) |
| `POST /v1/tweets/{id}/hide`               | none                                                                             | hide a reply (you must be the conversation author)               |
| `DELETE /v1/tweets/{id}/hide`             | none                                                                             | unhide a reply                                                   |
| `POST /v1/users/{handle}/follow`          | none                                                                             | follow a user                                                     |
| `DELETE /v1/users/{handle}/follow`        | none                                                                             | unfollow a user                                                   |
| `POST /v1/users/{handle}/mute`            | none                                                                             | mute a user (hides their posts)                                   |
| `DELETE /v1/users/{handle}/mute`          | none                                                                             | unmute a user                                                     |
| `POST /v1/users/{handle}/block`           | none                                                                             | block a user                                                      |
| `DELETE /v1/users/{handle}/block`         | none                                                                             | unblock a user                                                    |
| `GET /v1/scheduled`                       | none                                                                             | your scheduled (unsent) tweets (account-scoped)                   |
| `POST /v1/scheduled`                      | `{"text": "...", "execute_at": <unix>}`                                          | schedule a tweet for a future time                                |
| `PATCH /v1/scheduled/{id}`                | `{"text": "...", "execute_at": <unix>}`                                          | replace a scheduled tweet's text and send time; both are required and `execute_at` must be in the future |
| `DELETE /v1/scheduled/{id}`               | none                                                                             | cancel a scheduled tweet                                          |
| `POST /v1/drafts`                         | `{"text": "..."}`                                                                | save a draft tweet, returns `{"id": "..."}`                       |
| `PATCH /v1/drafts/{id}`                   | `{"text": "..."}`                                                                | replace a draft's text; `text` must not be blank                  |
| `DELETE /v1/drafts/{id}`                  | none                                                                             | delete a draft tweet                                              |
| `POST /v1/grok/chat`                      | `{"messages": [{"role": "user", "content": "..."}], "conversation_id": "..."}`   | chat with Grok; omit `conversation_id` to start a new chat        |
| `POST /v1/calls`                          | `{"start": <unix>, "tz": "Europe/Istanbul", "duration_minutes": 30, "title": "...", "description": "...", "rrule": "FREQ=WEEKLY;COUNT=4", "attendee_user_ids": ["<id>"], "guest_emails": ["..."], "notify_by_email": false}` | schedule an X Calls event and get its `id` and `meeting_url`; `start` is unix seconds on a whole minute, `tz` an IANA zone (x.com refuses an unknown one with 400), `duration_minutes` defaults to 60, `rrule` is an RFC 5545 rule without the `RRULE:` prefix |
| `PATCH /v1/calls/{id}`                    | `{"scope": "THIS", "occurrence_start": <unix>, "title": "..."}`                  | change event occurrences: `scope` is `THIS`, `THIS_AND_FOLLOWING` or `ALL`, and every scope but `ALL` needs the occurrence's `occurrence_start` from a calendar read; fields left out stay; `start` needs `tz` and `tz` goes only with `start`; `rrule` `""` stops a repeat; an empty `attendee_user_ids` leaves only your account invited, as the X Calls app does |
| `DELETE /v1/calls/{id}?scope=&occurrence_start=&notify_by_email=` | none                                                     | cancel event occurrences named as for `PATCH`                     |
| `POST /v1/calls/{id}/rsvp`                | `{"scope": "ALL", "status": "ACCEPTED"}`                                         | answer an invitation: `ACCEPTED`, `DECLINED` or `TENTATIVE`       |
| `PUT /v1/calls/{id}/reminder`             | `{"scope": "ALL", "minutes": 15}`                                                | your reminder, 0 to 10080 minutes before the start                |
| `PUT /v1/calls/{id}/metadata`             | `{"scope": "ALL", "color": "BLUE", "hidden": false}`                             | replace your own color (`GRAY`, `RED`, `ORANGE`, `YELLOW`, `GREEN`, `TEAL`, `BLUE`, `PURPLE`, `MAGENTA` or `""`) and hidden flag |
| `POST /v1/calls/external/rsvp`            | `{"provider": "GOOGLE", "external_id": "...", "status": "ACCEPTED", "all_occurrences": false}` | answer an event of a linked Google or Outlook calendar by the `external` values a calendar read shows |
| `POST /v1/calls/calendars/refresh`        | none                                                                             | ask x.com to read the linked calendars again                      |
| `DELETE /v1/calls/calendars/{provider}`   | none                                                                             | remove the linked `google` or `outlook` calendar                  |
| `POST /v1/lists`                          | `{"name": "...", "description": "...", "is_private": false}`                     | create a list, returns `{"id": "..."}`                            |
| `PATCH /v1/lists/{id}`                    | `{"name": "...", "description": "...", "is_private": true}`                      | update a list (omit fields to leave unchanged)                    |
| `DELETE /v1/lists/{id}`                   | none                                                                             | delete a list                                                     |
| `POST /v1/lists/{id}/members`             | `{"user_id": "<id>"}`                                                            | add a member to a list                                            |
| `DELETE /v1/lists/{id}/members/{userId}`  | none                                                                             | remove a member from a list                                       |
| `POST /v1/lists/{id}/mute`                | none                                                                             | mute a list                                                       |
| `DELETE /v1/lists/{id}/mute`              | none                                                                             | unmute a list                                                     |
| `POST /v1/communities/{id}/join`          | none                                                                             | join an open community                                            |
| `DELETE /v1/communities/{id}/join`        | none                                                                             | leave a community                                                 |
| `POST /v1/lists/{id}/subscribe`           | none                                                                             | subscribe to a list                                               |
| `DELETE /v1/lists/{id}/subscribe`         | none                                                                             | unsubscribe from a list                                           |
| `POST /v1/dm/conversations/{id}/messages` | `{"text": "..."}`                                                                | send a direct message into a conversation                         |
| `POST /v1/dm/users/{id}/messages`         | `{"text": "..."}`                                                                | send a direct message to a user by numeric id; x.com opens the conversation when there is none; 403 when the user does not take the account's messages (nothing is sent), 404 for an id with no account |
| `DELETE /v1/dm/conversations/{id}`        | none                                                                             | delete (leave) a DM conversation                                  |
| `DELETE /v1/users/{handle}/follower`      | none                                                                             | remove a follower                                                 |
| `POST /v1/users/{handle}/follow-request/accept` | none                                                                       | accept a user's request to follow the account; 409 when the user has no pending request |
| `POST /v1/users/{handle}/follow-request/deny` | none                                                                         | deny a user's request to follow the account; 409 when the user has no pending request |
| `DELETE /v1/users/{handle}/follow-request` | none                                                                            | cancel the account's own pending request to follow a protected user; 409 when there is none |
| `POST /v1/account/username`               | `{"username": "..."}`                                                            | change your @username                                             |
| `PATCH /v1/account/profile`               | `{"name": "...", "url": "...", "location": "...", "description": "..."}`         | update your profile (omit fields to leave unchanged)              |
| `PUT /v1/account/profile/image`           | `{"image_base64": "..."}`                                                        | set your avatar from base64                                       |
| `PUT /v1/account/profile/banner`          | `{"banner_base64": "..."}`                                                       | set your banner from base64                                       |
| `POST /v1/account/password`               | `{"current_password": "...", "new_password": "..."}`                             | change your password (may rotate the session; re-capture cookies) |

```bash
curl -H "Authorization: Bearer $KEY" http://localhost:8430/v1/users/example_user
curl -H "Authorization: Bearer $KEY" -H "X-Account: example_user" http://localhost:8430/v1/home
```

## API docs (OpenAPI)

`/openapi.json` is generated at startup from the `/v1` route table and the real
Go response types (via reflection), so it never drifts from the code: add a
route and it appears in the schema. `/docs` serves Swagger UI (vendored, no CDN)
against `/openapi.json`. Both are open (no API key), like `/health`.

```bash
curl http://localhost:8430/openapi.json
open http://localhost:8430/docs
```

The documentation site in `docs/` (VitePress) keeps a copy of the document in
`docs/public/`. `make test` fails when it differs from the code; regenerate it
with `make docs-spec`. Preview the site with `cd docs && npm ci && npm run docs:dev`.

## Admin panel

- **Rotation map** — the account pool drawn as a transit map: one station per
  account, an **All operations** line, and one line per operation with a locked
  account, each lock with its time left. A station's shape gives its state
  (ready, locked, capped for the day, disabled), and a click opens that
  account on **Accounts**. A summary counts enabled and capped accounts, locked
  operations and failed requests of the last 24 hours (5xx answers and x.com
  errors such as a 429, not the caller's own 4xx mistakes); map and summary refresh
  every 30 seconds. Recent requests are listed below.
- **Accounts** — add/enable/disable/delete accounts; shows state and active
  per-op locks (which operations each account is cooling down on). **Test cookies** runs
  one account-scoped read and reports the handle the cookies identify, so a dead
  cookie surfaces before a user request hits it. A real auth failure disables the
  account; a transient error or a rate limit leaves it enabled. Each account
  sends through its own proxy (set when you add it, or with **Proxy** on its
  row) or, when it has none, through the Settings proxy. Its API calls, media
  uploads, the cookie check when it is added and the x.com home page loaded with
  its cookies all go through that proxy. A proxy change applies on the
  account's next request, with no restart. The panel shows only the scheme,
  host and port of a proxy, never its user name or password.
- **API keys** — create (shown at the top once, viewable later in the table),
  toggle, delete; set write permission and bound account.
- **Request log** — every `/v1` request (method, path, status, upstream status, latency,
  account, key, IP, error) with path filter and paging.
- **Query IDs** — refresh each operation's `queryId` live from x.com's web
  client (they rotate on web releases). The refresh reads the main client
  bundles and every chunk the client loads on demand, where lists, bookmarks,
  communities, Grok and others live, so it updates about 900 operations, not
  only the ones in the main bundle. Overrides persist and win over the embedded
  `ops.json`, while `variables` stay from `ops.json`. The same refresh reads
  each op's `featureSwitches` and adds any flag x.com introduced that `ops.json`
  lacks (defaulted off), so each request carries the flags the web client
  sends. x.com answers a request whose features lack a flag with data, not with
  a stale-features error (code 336). The first refresh after a start downloads all chunks (about
  32 MB); the server keeps what it read in memory, so later refreshes download
  only new chunks. A chunk that fails to download twice stops the refresh, and
  nothing is stored. The refresh also reads the X Calls app on `call.x.com`,
  which holds the calendar operations, and the XChat app on `chat.x.com`;
  when one of them cannot be read, the refresh logs it and keeps the other ids. The refresh needs no account: it reads the web client
  from `x.com/i/jf/`, which x.com serves without a sign-in. When that page
  lacks the client, the refresh loads `x.com/home` with the cookies of the
  first enabled account.
- **Settings** — toggle writes, the public no-auth fallback, log retention, the
  per-account daily request cap, and transport (proxy / User-Agent / TLS client
  profile / `x-client-transaction-id` override). The TLS client profile (a
  tls-client `chrome_*` profile name) sets the browser fingerprint; move it to a
  newer Chrome profile if x.com starts returning Cloudflare 403 blocks. Transport changes apply on restart; writes, fallback,
  daily cap, accounts and keys apply live.

## Public no-auth fallback (optional)

Off by default. Enable it in Settings (`enable_public_fallback`). When every
account is exhausted/cooling down, or an authed read is rejected (401/403),
`GET /v1/users/{handle}` (non-numeric) and `GET /v1/tweets/{id}` /
`/v1/tweets/{id}/result` fall back to a chain of credential-free tiers, tried
cheapest first:

| Tier | Surface | Needs | Serves |
|------|---------|-------|--------|
| 0 | `cdn.syndication.twimg.com` (x.com's own embed endpoint) | nothing | a single tweet |
| 1 | guest GraphQL, token minted from `1.1/guest/activate.json` | nothing | a single tweet, a profile |
| 2 | `api.fxtwitter.com` | nothing | a single tweet, a profile |

Tiers 0 and 1 stay on x.com's own hosts, so the queried id or handle never
leaves them. The FxTwitter step is last precisely because it is the only one that
discloses the query to a third party. The guest token is cached and re-minted on
rejection.

Tier 0 is skipped when its reply cannot stand for the requested tweet: for a
retweet id the embed endpoint returns the original tweet, so the chain moves on
to tier 1, which returns the retweet. For a long tweet the embed endpoint cuts
the text, so tier 1 answers with the full text. A quote tweet also goes to tier
1, because the embed endpoint cuts a long quoted text without saying so.

The thread form returns `{tweet, replies: []}`, because no credential-free tier
serves a reply thread. Timelines and search have no fallback at all: x.com serves
neither to a logged-out client.

`/v1/users/{handle}/tweets/syndication` is a separate route, not a fallback. It
reads the embedded profile timeline x.com serves with no account. That page is a
selection x.com picks, not the newest posts: on the pages read, none of the
account's newest posts were on it, and its order is not by date. It has one page
and no cursor, and it cuts a long post at about 280 characters with no mark. x.com
allows 30 reads per 15 minutes from one IP. After x.com refuses, or after the last
read of a window, the route answers 429 with `Retry-After` until x.com's reset time
and does not ask x.com in that time.

`/v1/tweets/{id}/oembed` is also a separate route that uses no account. It returns
x.com's oEmbed reply: `html` holds the embed blockquote, `width` is 550 unless
`maxwidth` is set, and `height` is always null. For a repost id x.com embeds the
original post. x.com silently drops an option value it does not take (for example
`theme=Dark`) and moves a `maxwidth` outside 220 to 550 into that range, so the
route checks every option and answers 400 for a bad value without asking x.com.
`theme` is `light` or `dark`; `align` is `left`, `right`, `center` or `none`; the
four flags take `true`, `1`, `false` or `0`. `hide_thread` hides the parent post
only when the tweet is a reply.

## Docker

```bash
docker compose up -d --build api      # http://127.0.0.1:8430/admin
docker compose logs -f api
docker compose down
```

The SQLite database is bind-mounted from the repo's `./data`, so it survives
`docker compose down`. On Docker Desktop, do not open it from the host (for
example with `sqlite3`) while the container runs: SQLite file locks do not cross
the bind mount, so the two sides can write at the same time and lose data. Stop
the container first, or open a copy of `x-rest-api.db` and
`x-rest-api.db-wal`. The port is published on
`127.0.0.1` because the service terminates no TLS and the database holds
plaintext cookies and API keys; put a TLS proxy in front to expose it.

Without compose:

```bash
docker build -t x-rest-api .
docker run -p 127.0.0.1:8430:8430 -v "$PWD/data:/app/data" x-rest-api
```

## Testing

```bash
make test                          # offline parser + tx golden + store tests, no network
docker compose run --rm test       # the same suite in the container
```

The compose `test` service builds the Dockerfile's `test` stage and runs
`make test` (`go test -count=1`, cache disabled). It publishes no port and needs
no cookies. `helper-projects/` is excluded by `.dockerignore`, so it never enters
the image.

Live tests call the real x.com and sit behind the `live` build tag, so neither
`make test` nor CI runs them. They read the `auth_token` and `ct0` cookies of one
account from a `cookie.txt` (JSON cookie export) in the repo root and skip when
the file is missing. Every write they make is reversed in the same test.
`XAPI_LIVE_MANIFEST=1` runs a queryId refresh first, so the tests send the ids
x.com serves today.

```bash
go test -tags live -run TestLiveReads -count=1 -v ./internal/xapi/
XAPI_LIVE_MANIFEST=1 go test -tags live -run TestLiveReads -count=1 -v ./internal/xapi/
```

## Security notes

- Account cookies and API keys are stored in SQLite as plaintext, by design; keep
  the DB file and its volume private (it is created `0600`).
- The panel serves on the same port as the API; put the whole service behind TLS
  and network controls if it is exposed beyond localhost.

## Responsible use

Only against your own account or authorized targets. Rate-limit, keep counts
modest. Datacenter IPs (a VPS) are the top flag signal; run from a residential IP
or set a residential proxy in Settings, or one per account on the Accounts page.

## Layout

```
cmd/x-rest-api/main.go   entrypoint: port, DB, session, server, graceful shutdown
internal/config          PORT / DB_PATH only
internal/store           SQLite: settings, admins, sessions, accounts, keys,
                         logs, query_ids, account_locks (per-op rotation locks)
internal/xapi            shared transport (Session) + per-account client, parsers,
                         ops.json, x-client-transaction-id generator,
                         credential-free read tiers (syndication, guest, FxTwitter)
internal/openapi         OpenAPI 3 generator (reflection-based schema + spec)
internal/server          /v1 router, API-key + logging middleware,
                         rotation pool, /openapi.json, vendored Swagger UI /docs
internal/server/admin    htmx admin panel and rotation map (templates + static, go:embed)
```

## License

MIT. See [LICENSE](LICENSE).
