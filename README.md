# x-rest-api

A self-hosted REST API over x.com (Twitter), written in Go. It reads and writes through x.com's private GraphQL and REST 1.1 surface with a pool of signed-in accounts, and it ships an htmx admin panel for accounts, API keys, feeds, logs and settings. The API (`/v1`) and the panel (`/admin`) share one port.

Documentation in English and Turkish, with the full `/v1` API reference: https://xapi.hermestech.uk

## Contents

- [Features](#features)
- [Quick start](#quick-start)
- [Configuration](#configuration)
- [Account selection](#account-selection)
- [Endpoints](#endpoints)
- [API docs (OpenAPI)](#api-docs-openapi)
- [Admin panel](#admin-panel)
- [Public no-auth fallback](#public-no-auth-fallback-optional)
- [Docker](#docker)
- [Testing](#testing)
- [Security notes](#security-notes)
- [Responsible use](#responsible-use)
- [Layout](#layout)
- [License](#license)

## Features

- **Browser-grade transport.** Upstream requests go through [`tls-client`](https://github.com/bogdanfinn/tls-client) impersonating Chrome, so the TLS and HTTP/2 fingerprint matches a browser. API, guest and page requests also send Chrome's headers in Chrome's order: the `sec-ch-ua` client hints built from the User-Agent's Chrome version and OS, and the `sec-fetch-*` metadata.
- **Real `x-client-transaction-id`.** The header is generated at runtime, so search and the other hardened operations work without a captured token.
- **Multi-account pool.** Reads rotate across accounts with per-operation failover, rate-limit reserves and a daily cap. Banned or suspended accounts are disabled automatically.
- **One consistent `/v1` surface.** No query strings: inputs travel in the path, in headers or in a JSON body. `Accept` picks JSON, CSV, RSS or x.com's raw reply.
- **Saved RSS feeds** at secret, keyless addresses for feed readers.
- **Self-healing query ids.** The admin panel refreshes every operation's `queryId` and feature flags from x.com's web client.
- **Generated OpenAPI document** and a vendored Swagger UI.
- **Admin panel** with a rotation map, per-operation locks, request logs and settings.

## Quick start

Build from source with the Go toolchain that `go.mod` names, or use [Docker](#docker).

```bash
make build
PORT=8430 ./bin/x-rest-api
```

Then open `http://localhost:8430/admin`:

1. The first visit shows a setup wizard. Create the admin account.
2. Add one or more x.com accounts by their `auth_token` and `ct0` cookies (DevTools -> Application -> Cookies -> x.com). x.com refuses a user name and password sign-in from the server, so accounts are added by their cookies.
3. Create an API key, optionally with write permission and a bound account.
4. Call the API with `Authorization: Bearer <key>`.

## Configuration

Only the listen port and the SQLite path come from the environment. Every other setting (accounts, API keys, proxy, writes, retention) lives in SQLite and is managed from `/admin`.

| Key       | Default              | Purpose                                                 |
|-----------|----------------------|---------------------------------------------------------|
| `PORT`    | `8430`               | listen port (binds `0.0.0.0`)                           |
| `DB_PATH` | `data/x-rest-api.db` | SQLite file (holds plaintext cookies/keys; kept `0600`) |

## Account selection

- **Reads rotate.** A read goes to the next enabled account, round-robin. An account that returns 429 or 404, or whose `x-rate-limit-remaining` falls to the reserve below, is locked **for that operation only** until its `x-rate-limit-reset` and skipped (failover). x.com rate-limits each GraphQL operation separately, so an account cooling down on `search` still serves timelines. An account x.com cannot be reached through (its proxy is down, the connection is refused or times out) is locked on that operation for 5 minutes and the read moves to the next account; a read pinned with `X-Account` gets 502 instead. Active per-operation locks show in `/admin`.
- **Rate-limit reserve.** Rotation leaves part of each operation's limit unused, so the account owner can still use x.com. Once `x-rate-limit-remaining` falls to `rate_limit_reserve_pct` percent of `x-rate-limit-limit` (Settings, default 10, rounded up), the account is skipped on that operation until `x-rate-limit-reset`. With 10, an operation with limit 50 stops at 5 left and one with limit 300 at 30 left; 0 uses the whole limit. Reads pinned with `X-Account` and account-scoped reads still go through.
- **`X-Account: <label>`** pins any read to one account instead of rotating. The label is the account's x.com handle without the `@`; `/admin` reads it from the cookies when the account is added and refreshes it on every account test.
- **Account-scoped reads** (everything under `/v1/me`, DMs, X Calls and the routes marked "account-scoped" below) read the signed-in account's own data, so they never rotate and need a specific account. The server takes `X-Account` first, then the account the API key is bound to; with neither it answers 400. A key bound to an account needs no header.
- **Bans auto-disable.** When x.com reports bad or expired cookies or access denied (error code 32 or 326, 88 with budget left, or 403 "OK"), the account is turned off (`enabled=0`) with the reason shown in `/admin`; re-enable it after fixing the cookies. A suspended account (error code 64) is turned off the same way, with a reason that starts with "suspended by x.com". The account test in `/admin` also reads x.com's suspended flag (`account/verify_credentials.json`), so a suspended account is caught before a request fails. A stale-features error (code 336) triggers a queryId refresh.
- **Daily cap.** A per-account request cap (`daily_request_limit` in Settings, 0 = unlimited) benches an account for the rest of the UTC day once it serves that many reads, which spreads load and lowers the flag risk.
- **Writes never rotate.** A write acts as one identity, so it picks its account the same way (`X-Account`, else the key's bound account) and returns 400 without one. Writes also need `enable_writes` on in Settings and a key with write permission.

## Endpoints

Every `/v1` route needs the Bearer key. `/health`, `/openapi.json`, `/docs` and `/feeds/{token}` are open. Success is `{"data": ...}`; failure is `{"error": {"message": ...}}`.

### Request rules

- **No query string.** A `/v1` or `/feeds` request whose URL carries a query string, a bare `?` included, gets 400 `query strings are not accepted`. Inputs go in the path, in headers, or in a JSON body of at most 64 KiB.
- **Paging travels in headers.** `X-Count` sets how many items a list read returns: 1 to 200, default 40, unless the API reference gives the route another range. A value that is not a whole number in that range is 400, and the message names the largest value. Each page asks x.com for 100 items and comes back whole, so a reply can hold more items than `X-Count` (up to about 100 at a lower value). The next cursor comes back in the `X-Next-Cursor` header and, in JSON, in `next_cursor`; send it in `X-Cursor` to read the next page.
- **`Accept` picks the reply form.** A form the route does not offer gets 406; the API reference lists the forms of each route.

  | `Accept`                                    | Reply                                        |
  |---------------------------------------------|----------------------------------------------|
  | none, `*/*` or `application/json`           | JSON `{"data": ..., "next_cursor": ...}`     |
  | `text/csv`                                  | CSV, list replies only                       |
  | `application/rss+xml`                       | RSS, tweet lists only                        |
  | `application/vnd.x-rest-api.raw+json`       | x.com's unparsed reply as `{"data": ...}`    |

  A raw reply has no `X-Next-Cursor`: take the next cursor from x.com's reply, the `Bottom` cursor entry on timelines and `slice_info.next_cursor` on slice lists such as community members. When x.com reports an error and returns no data, the answer is 403 for a permission error and 502 otherwise. Routes marked "raw" have no flat model and answer x.com's reply for both `application/json` and the raw media type.
- **Reads that take more than ids are `POST` with a JSON body**: searches, bulk lookups, jobs, oEmbed, analytics and X Calls windows. They are reads: they rotate accounts like any read and need no write permission.
- **An optional selector is a path segment.** The bare path gives the default and a longer path picks another value: `/replies` and `/replies/{sort}`, `/translation` and `/translation/{lang}`, `/posts-only` and `/posts-only/popular`.
- **A toggle is one path.** `POST` turns it on and `DELETE` turns it off, as in `/v1/tweets/{tweetId}/like`.
- **Handles.** Any endpoint that takes a `{handle}` also accepts a numeric id, an `@handle`, or a profile URL (`x.com/<handle>`, `x.com/i/user/<id>`), percent-encoded in the path. A `GET` on `/v1/users/search`, `/v1/users/lookup`, `/v1/users/identities` or `/v1/users/latest-tweets` reads the user with that handle.

### Parsed tweets and users

Parsed tweets include:

- media with every video variant, plus a `url` that picks the best one; an `alt_text` on a photo or GIF when x.com sends alt text for it (x.com does not allow alt text on videos); `tags` with the users tagged in a photo or video, each as `user_id`, `screen_name` and `name`;
- entities (hashtags, cashtags, mentions, links), nested quote and retweet, cards and polls, and conversation and reply ids;
- `is_ai` when x.com labels the media as AI-generated, and `is_paid_partnership` when x.com shows the "Paid partnership" label;
- `promoted` with the `advertiser_screen_name` when x.com placed the tweet in a timeline as an ad;
- `viewer_liked`, `viewer_retweeted` and `viewer_bookmarked` for the account that served the read (pin one with `X-Account`; absent on guest-token reads);
- `possibly_sensitive` when x.com marks the tweet as possibly sensitive (x.com sends it only on tweets with media or links);
- `edit_control` (`edit_tweet_ids` oldest first, `editable_until`, `edits_remaining`, `is_edit_eligible`);
- `reply_settings` with the X API v2 value of who can reply (`everyone`, `mentionedUsers`, `following`, `subscribers` or `verified`); a policy with no v2 value keeps x.com's name, and the field is absent when the tweet came from the FxTwitter fallback;
- `tombstone` with the sentence x.com shows in place of a deleted or protected tweet (only in the reply list of `/v1/tweets/{tweetId}`; such an item carries only `rest_id`);
- `community_id` with the Community the tweet was posted in, when x.com sends it (x.com sends only the id);
- `grok_translation` and `community_note_translation` with the English Grok translation x.com attaches to some non-English tweets and to their shown community note.

Parsed users carry the richer profile fields, plus:

- `viewer_following`, `viewer_followed_by`, `viewer_blocking`, `viewer_blocked_by`, `viewer_muting` and `viewer_can_dm` for the account that served the read (pin one with `X-Account`; absent on guest-token reads);
- for a professional account, `professional_type` (`Business` or `Creator`), `professional_category` and `professional_category_id`; x.com sends a category list, and only its first entry is kept;
- `parody_commentary_fan_label` with the profile label `Parody`, `Commentary` or `Fan`, left out for an account without one.

### Reads

All `GET`.

| Endpoint                                         | Description                                                                       |
|--------------------------------------------------|-----------------------------------------------------------------------------------|
| `/health`                                        | liveness (no auth)                                                                |
| `/openapi.json`                                  | OpenAPI schema, auto-generated from the route table (no auth)                     |
| `/docs`                                          | Swagger UI over `/openapi.json`, vendored (no auth)                               |
| `/v1/users/{handle}`                             | profile (a numeric `{handle}` uses UserByRestId)                                  |
| `/v1/users/{handle}/id`                          | resolve one handle or numeric id to `{id, username}`                              |
| `/v1/users/{handle}/tweets`                      | a user's posts                                                                    |
| `/v1/users/{handle}/tweets/syndication`          | up to about 100 posts x.com picked for its embedded profile timeline, no account used; not the newest, one page, long posts cut, 30 reads per 15 minutes per IP |
| `/v1/users/{handle}/replies`                     | posts + replies                                                                   |
| `/v1/users/{handle}/replies-only`                | replies only (no standalone posts)                                                |
| `/v1/users/{handle}/reposts`                     | a user's reposts                                                                  |
| `/v1/users/{handle}/posts-only`                  | a user's own posts without reposts, newest first                                  |
| `/v1/users/{handle}/posts-only/popular`          | the same posts, most-liked first                                                  |
| `/v1/users/{handle}/media`                       | media posts                                                                       |
| `/v1/users/{handle}/highlights`                  | highlights                                                                        |
| `/v1/users/{handle}/article-tweets`              | posts that carry a user's long-form Articles (the profile's Articles tab)         |
| `/v1/users/{handle}/likes`                       | a user's liked tweets                                                             |
| `/v1/users/{handle}/mentions`                    | tweets mentioning a user                                                          |
| `/v1/users/{handle}/followers`                   | followers                                                                         |
| `/v1/users/{handle}/following`                   | following                                                                         |
| `/v1/users/{handle}/verified-followers`          | verified (blue) followers                                                         |
| `/v1/users/{handle}/followers-you-know`          | followers that your account follows (account-scoped)                              |
| `/v1/users/{handle}/subscriptions`               | creators the user subscribes to                                                   |
| `/v1/users/{handle}/affiliates`                  | a user's business-profile affiliates                                              |
| `/v1/users/{handle}/lists`                       | lists a user owns                                                                 |
| `/v1/users/{handle}/lists/{slug}`                | list metadata by the owner's handle and the list's slug                           |
| `/v1/users/{handle}/list-memberships`            | lists a user is a member of (`is_member` there does not describe this user)       |
| `/v1/users/{handle}/about`                       | account origin, username history, identity verification                           |
| `/v1/users/{handle}/xchat`                       | whether the user has set up XChat (public key count, no key material) and the chat permissions x.com shows the reading account |
| `/v1/users/{handle}/translation`                 | Grok's English translation of the profile description                             |
| `/v1/users/{handle}/translation/{lang}`          | the same into `{lang}`, one of the 47 x.com web languages                         |
| `/v1/tweets/{tweetId}`                           | focal tweet + reply thread; 404 when the tweet is deleted or withheld (a withheld tweet gives x.com's sentence as the message) |
| `/v1/tweets/{tweetId}/single`                    | single tweet, no thread                                                           |
| `/v1/tweets/{tweetId}/thread`                    | the author's self-thread the tweet belongs to, root first; 404 like `/v1/tweets/{tweetId}` |
| `/v1/tweets/{tweetId}/replies`                   | direct replies in x.com's default ranking (relevance); 404 like `/v1/tweets/{tweetId}` |
| `/v1/tweets/{tweetId}/replies/{sort}`            | direct replies ranked by `relevance`, `recency` or `likes`                        |
| `/v1/tweets/{tweetId}/history`                   | edit history (raw)                                                                |
| `/v1/tweets/{tweetId}/translation`               | the tweet's English machine translation (Google, as the web client's Translate post) |
| `/v1/tweets/{tweetId}/translation/{lang}`        | the same into `{lang}`, for example `de` or `pt-br`; a code x.com does not translate into is 400 |
| `/v1/tweets/{tweetId}/grok-translation`          | Grok's English translation of the tweet                                           |
| `/v1/tweets/{tweetId}/grok-translation/{lang}`   | Grok's translation into `{lang}`, one of the 47 x.com web languages               |
| `/v1/tweets/{tweetId}/note-translation`          | Grok's English translation of the community note the tweet shows; 404 without one |
| `/v1/tweets/{tweetId}/retweeters`                | who reposted                                                                      |
| `/v1/tweets/{tweetId}/likers`                    | who liked                                                                         |
| `/v1/tweets/{tweetId}/quotes`                    | tweets quoting a tweet                                                            |
| `/v1/tweets/{tweetId}/hidden`                    | hidden replies under a tweet                                                      |
| `/v1/tweets/{tweetId}/notes`                     | community notes on a tweet, including proposals awaiting ratings                  |
| `/v1/community-notes/{noteId}`                   | one community note with the id of the tweet it is on; 404 for an unknown note id  |
| `/v1/community-notes/contributors/{alias}`       | a note contributor's profile and note/rating counts (alias is case-sensitive); 404 for an unknown alias |
| `/v1/community-notes/contributors/{alias}/notes` | notes a contributor wrote; empty when they wrote none, 404 for an unknown alias   |
| `/v1/community-notes/timeline`                   | tweets on the Community Notes home page (recent tweets with a note rated helpful) |
| `/v1/community-notes/public-data`                | download links of the latest Community Notes public data files                    |
| `/v1/lists/{listId}`                             | list metadata                                                                     |
| `/v1/lists/{listId}/tweets`                      | list timeline                                                                     |
| `/v1/lists/{listId}/members`                     | list members                                                                      |
| `/v1/lists/{listId}/subscribers`                 | list subscribers                                                                  |
| `/v1/spaces/{spaceId}`                           | Space info by id (raw)                                                            |
| `/v1/spaces/{spaceId}/stream`                    | a Space's live stream status (playback source, share url)                         |
| `/v1/broadcasts/{broadcastId}`                   | live video Broadcast metadata (separate surface from a Space)                     |
| `/v1/broadcasts/{broadcastId}/stream`            | a Broadcast's live stream status (playback source, share url)                     |
| `/v1/hashflags`                                  | active hashflag emojis (hashmojis)                                                |
| `/v1/communities/{communityId}`                  | community details: counts, policies, rules, creator, admin; 404 if unknown        |
| `/v1/communities/{communityId}/tweets`           | community timeline                                                                |
| `/v1/communities/{communityId}/media`            | community media-only timeline                                                     |
| `/v1/communities/{communityId}/hashtags/{tag}`   | community timeline filtered to one hashtag (send the tag without `#`)             |
| `/v1/communities/{communityId}/members`          | community members                                                                 |
| `/v1/communities/{communityId}/moderators`       | community moderators                                                              |
| `/v1/trends`                                     | trends of the trending category (raw)                                             |
| `/v1/trends/categories/{category}`               | trends of `trending`, `news`, `sport` or `entertainment` (raw)                    |
| `/v1/trends/sidebar`                             | personalized "What's happening" trends (ExploreSidebar)                           |
| `/v1/trends/locations`                           | every place x.com keeps trends for, with its WOEID                                |
| `/v1/trends/locations/{woeid}`                   | trends of one place by WOEID (`1` is worldwide); 404 if x.com has none            |
| `/v1/trends/locations/{woeid}/without-hashtags`  | the same, hashtag trends left out                                                 |
| `/v1/trends/locations/closest/{lat}/{long}`      | the trend place closest to the coordinates                                        |
| `/v1/explore`                                    | Explore "For You" trends, incl. AI news stories (ExplorePage) with `trend_id`     |
| `/v1/trends/ai/{trendId}`                        | AI news story by `trend_id`: title, summary, topics, timeline ids; 404 if unknown |
| `/v1/trends/ai/{trendId}/posts`                  | posts of an AI news story, from its Top timeline                                  |
| `/v1/trends/ai/{trendId}/posts/latest`           | posts of an AI news story, from its Latest timeline                               |
| `/v1/trends/stories`                             | "Today's News" stories of the `Top Stories` topic; `X-Count` 1 to 250             |
| `/v1/trends/stories/{topic}`                     | stories of another topic (`For You`, `News`, `Sports`), percent-encoded          |
| `/v1/topics/{topicId}`                           | a topic's name, description and icon by numeric id (TopicByRestId)                |
| `/v1/jobs/{jobId}`                               | job details                                                                       |
| `/v1/dm/inbox`                                   | direct message inbox (account-scoped)                                             |
| `/v1/dm/conversations/{conversationId}`          | a DM conversation (account-scoped)                                                |
| `/v1/calls/calendars`                            | Google and Outlook calendars linked to your X Calls calendar (account-scoped)     |
| `/v1/feeds`                                      | this key's saved RSS feeds, without their addresses (see Feeds below)             |
| `/v1/me`                                         | your own profile                                                                  |
| `/v1/me/home`                                    | home feed, ranked For You                                                         |
| `/v1/me/home/following`                          | home feed, the chronological Following timeline                                   |
| `/v1/me/bookmarks`                               | bookmarks                                                                         |
| `/v1/me/bookmarks/folders`                       | bookmark folders (raw)                                                            |
| `/v1/me/bookmarks/folders/{folderId}`            | tweets in a bookmark folder                                                       |
| `/v1/me/lists`                                   | your own lists                                                                    |
| `/v1/me/mutes`                                   | muted accounts                                                                    |
| `/v1/me/blocks`                                  | blocked accounts                                                                  |
| `/v1/me/notifications`                           | notifications timeline (raw)                                                      |
| `/v1/me/spaces/live`                             | live Spaces from your network                                                     |
| `/v1/me/suggestions`                             | who-to-follow recommendations                                                     |
| `/v1/me/suggestions/creators`                    | who-to-follow recommendations limited to creators                                 |
| `/v1/me/drafts`                                  | your saved draft tweets (raw)                                                     |
| `/v1/me/scheduled-tweets`                        | your scheduled (unsent) tweets (raw)                                              |
| `/v1/me/follow-requests/incoming`                | users waiting for the account to accept their follow request, up to 100 per page  |
| `/v1/me/follow-requests/outgoing`                | protected users the account asked to follow, up to 100 per page                   |
| `/v1/me/articles`                                | your own published long-form Articles                                             |
| `/v1/me/articles/drafts`                         | your own draft long-form Articles                                                 |

### Reads with a body

All `POST`. Every body field is optional unless the description says otherwise.

| Endpoint                                | Body                                                         | Description                                                       |
|-----------------------------------------|--------------------------------------------------------------|-------------------------------------------------------------------|
| `/v1/tweets/search`                     | search filters (below) and `product` (`Top`, `Latest`, ...)  | keyword and filter search for tweets; `q` or one filter is required |
| `/v1/users/search`                      | search filters (below)                                       | keyword and filter search for users                               |
| `/v1/tweets/lookup`                     | `{"ids": ["<id>"]}`                                          | up to 100 tweets by numeric id                                    |
| `/v1/users/lookup`                      | `{"ids": ["<id>"]}` or `{"handles": ["example_user"]}`       | up to 100 profiles, by ids or by handles, not both                |
| `/v1/users/identities`                  | `{"ids": [...]}` or `{"handles": [...]}`                     | bulk `{id, username}`: ids map to usernames, handles map to ids (max 100) |
| `/v1/users/latest-tweets`               | `{"ids": [...], "handles": [...]}`                           | most recent tweet of each user (one per user, max 100 users)      |
| `/v1/communities/search`                | `{"q": "..."}`                                               | search communities by keyword (raw)                               |
| `/v1/communities/tweets/search`         | `{"q": "...", "product": "Latest"}`                          | posts of every Community (`Top` or `Latest`); a query with no search term is 400 |
| `/v1/jobs/search`                       | `{"keyword": "...", "location": "...", "location_id": "...", "location_type": "REMOTE", "employment_type": "FULL_TIME", "seniority": "...", "company": "...", "industry": "..."}` | search X Jobs |
| `/v1/jobs/locations/search`             | `{"query": "..."}`                                           | job location suggestions                                          |
| `/v1/tweets/{tweetId}/oembed`           | `{"theme": "dark", "lang": "en", "maxwidth": 400, "align": "center", "dnt": true, "hide_media": false, "hide_thread": false, "omit_script": false}` | x.com's oEmbed embed HTML for a tweet, no account used; a bad option value is 400, an id with no tweet 404 |
| `/v1/me/analytics`                      | `{"from_time": "...", "to_time": "...", "granularity": "Daily", "metrics": ["Impressions"], "verified_followers": false}` | account analytics by metric (raw, account-scoped) |
| `/v1/me/analytics/overview`             | `{"from": "...", "to": "..."}` (RFC 3339 or unix milliseconds) | typed account analytics (followers, engagements, follows; account-scoped); default the last 28 days |
| `/v1/calls/search`                      | `{"from": <unix>, "to": <unix>}`                             | your X Calls calendar between two unix times on a whole minute (default: now to 30 days on), one entry per occurrence of a repeating event; x.com adds its holiday calendar (account-scoped) |
| `/v1/users/{handle}/calls/search`       | `{"from": <unix>, "to": <unix>}`                             | the busy times a user's X Calls calendar shows your account: times and state only, no titles (account-scoped) |
| `/v1/calls/people/search`               | `{"q": "..."}` (required)                                    | accounts the X Calls app offers to invite; `X-Count` 1 to 50, default 8 (account-scoped) |

### Search filters

`/v1/tweets/search` and `/v1/users/search` build x.com's `rawQuery` from structured body fields, so you do not have to write operators by hand. Send `q` (kept verbatim) and/or any of these fields:

- the lists `from`, `to`, `mention`, `all_words`, `any_words`, `exact_phrases`, `exclude_words`, `hashtags`, `exclude_hashtags`;
- the strings `lang`, `tweet_type` (`originals_only`, `replies_only`, ...), `since` and `until` (YYYY-MM-DD), geo `place`, `geocode`, `near` + `within`, `list` (list id), `quoted_tweet_id`, `since_id`, `max_id`;
- the booleans `verified`, `blue_verified`, `has_images`, `has_videos`, `has_links`, `has_mentions`, `has_hashtags`;
- the integers `min_faves` (alias `min_likes`), `min_replies`, `min_retweets`.

Operators you already put in `q` are never duplicated. An unknown field is 400.

```bash
curl -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d '{"from": ["example_user"], "min_faves": 500, "has_links": true, "since": "2024-01-01"}' \
  http://localhost:8430/v1/tweets/search
```

### Feeds

A feed reader cannot send an API key, so RSS for a reader is a saved feed with a secret address.

| Endpoint                    | Body                                                                    | Description |
|-----------------------------|-------------------------------------------------------------------------|-------------|
| `POST /v1/feeds`            | `{"kind": "user", "handle": "example_user"}`, `{"kind": "list", "list_id": "<id>"}` or `{"kind": "search", "search": {<search filters>}}`; optional `count`, 1 to 100 (default 40) | save a feed and get `{"data": {"id": ..., "url": ...}}`; `url` is `/feeds/{token}` on the host the request came to, and it is shown only in this reply; search feeds need **Allow new search feeds** in Settings |
| `GET /v1/feeds`             | none                                                                    | this key's feeds, without their addresses |
| `DELETE /v1/feeds/{feedId}` | none                                                                    | delete one of this key's feeds; another key's feed is 404 |
| `GET /feeds/{token}`        | none                                                                    | the feed as RSS, no API key |

- The server keeps only a SHA-256 hash of the token, so a lost address cannot be shown again: delete the feed and save a new one.
- A feed reads x.com as the key that saved it and answers 404 once that key is disabled or deleted. Saving a feed needs no write permission, because it writes nothing to x.com.
- A feed reads x.com at most once per 5 minutes and is served with `Cache-Control: max-age=300`, so a leaked address cannot drain the accounts.
- A search feed is off by default: `POST /v1/feeds` with `kind: "search"` answers 403 until **Allow new search feeds** is enabled in Settings, because x.com watches `SearchTimeline` for automated polling. Saved search feeds keep working when the setting is off.
- The token never reaches a log: the access log writes `/feeds/{token}` in its place, and the request log writes `/feeds/<id>` for a saved feed and `/feeds/{token}` for an unknown address.

### Writes

Writes need `enable_writes` on in Settings, a key with write permission and a specific account.

| Endpoint                                  | Body                                                                             | Description                                                       |
|-------------------------------------------|----------------------------------------------------------------------------------|-------------------------------------------------------------------|
| `POST /v1/tweets`                         | `{"text": "...", "reply_to": "<id>", "quote_of": "<id>", "media_ids": ["<id>"], "tagged_users": ["<user id>"], "reply_settings": "following", "poll": {"choices": ["yes", "no"], "duration_minutes": 1440}, "community_id": "<id>", "broadcast": false}` | post a tweet, reply, or quote; `tagged_users` tags up to 10 distinct users, by numeric id, in every attached photo or video (400 without `media_ids`); x.com drops a user who does not allow tags without an error, so the reply's media `tags` list the users x.com kept; `reply_settings` limits who can reply (`everyone`, the default, `following`, `mentionedUsers`, `verified`, `subscribers` or `MyNetwork`); `poll` attaches a text poll with 2 to 4 non-blank choices of at most 25 characters and `duration_minutes` from 5 to 10080 (default 1440), needs `text` and cannot go with `media_ids` or `quote_of`; `community_id` posts in a community the account belongs to (403 otherwise, 404 for an unknown community) and cannot go with `reply_settings`; `broadcast` needs `community_id` and also shows the tweet to the account's followers |
| `POST /v1/tweets/long`                    | `{"text": "...", "reply_to": "<id>"}`                                            | post a long-form (note) tweet or reply (requires X Premium)       |
| `DELETE /v1/tweets/{tweetId}`             | none                                                                             | delete a tweet                                                    |
| `POST /v1/tweets/{tweetId}/like`          | none                                                                             | like a tweet                                                      |
| `DELETE /v1/tweets/{tweetId}/like`        | none                                                                             | remove a like                                                     |
| `POST /v1/tweets/{tweetId}/vote`          | `{"choice": 2}`                                                                  | vote in the tweet's poll; `choice` is the 1-based option number   |
| `POST /v1/tweets/{tweetId}/retweet`       | none                                                                             | repost a tweet                                                    |
| `DELETE /v1/tweets/{tweetId}/retweet`     | none                                                                             | remove a repost                                                   |
| `POST /v1/tweets/{tweetId}/bookmark`      | none                                                                             | bookmark a tweet                                                  |
| `DELETE /v1/tweets/{tweetId}/bookmark`    | none                                                                             | remove a bookmark                                                 |
| `POST /v1/tweets/{tweetId}/pin`           | none                                                                             | pin one of your tweets to your profile                            |
| `DELETE /v1/tweets/{tweetId}/pin`         | none                                                                             | unpin a tweet from your profile                                   |
| `PUT /v1/tweets/{tweetId}/reply-settings` | `{"reply_settings": "mentionedUsers"}`                                           | change who can reply to one of your tweets: `everyone`, `following`, `mentionedUsers`, `verified`, `subscribers` or `MyNetwork`, the `reply_settings` values tweet reads show (another account's tweet is 403) |
| `POST /v1/tweets/{tweetId}/hide`          | none                                                                             | hide a reply (you must be the conversation author)               |
| `DELETE /v1/tweets/{tweetId}/hide`        | none                                                                             | unhide a reply                                                   |
| `POST /v1/community-notes`                | `{"tweet_id": "<id>", "classification": "MisinformedOrPotentiallyMisleading", "tags": ["FactualError"], "text": "...", "trustworthy_sources": true}` | write a Community Note (403 when x.com refuses the account the write); `text` is at most 280 characters, a link counts as one |
| `DELETE /v1/community-notes/{noteId}`     | none                                                                             | delete a Community Note you wrote                                 |
| `POST /v1/community-notes/{noteId}/rating` | `{"tweet_id": "<id>", "helpfulness": "Helpful", "helpful_tags": ["Clear"], "not_helpful_tags": []}` | rate a Community Note (403 when x.com refuses the account the write) |
| `DELETE /v1/community-notes/{noteId}/rating` | none                                                                          | delete your rating of a Community Note                            |
| `POST /v1/media`                          | multipart field `file`, optional field `alt_text`                                | upload media, returns `media_id` for `media_ids`; `alt_text` sets the alt text under the rules below |
| `POST /v1/media/{mediaId}/alt-text`       | `{"text": "..."}`                                                                | set the alt text of media you uploaded, before a tweet attaches it (after that x.com answers 200 but the tweet keeps its alt text); `text` is at most 1000 UTF-16 code units (a character outside the Basic Multilingual Plane, such as most emoji, counts as 2) and must not be blank |
| `POST /v1/users/{handle}/follow`          | none                                                                             | follow a user                                                     |
| `DELETE /v1/users/{handle}/follow`        | none                                                                             | unfollow a user                                                   |
| `POST /v1/users/{handle}/mute`            | none                                                                             | mute a user (hides their posts)                                   |
| `DELETE /v1/users/{handle}/mute`          | none                                                                             | unmute a user                                                     |
| `POST /v1/users/{handle}/block`           | none                                                                             | block a user                                                      |
| `DELETE /v1/users/{handle}/block`         | none                                                                             | unblock a user                                                    |
| `DELETE /v1/users/{handle}/follower`      | none                                                                             | remove a follower                                                 |
| `POST /v1/lists`                          | `{"name": "...", "description": "...", "is_private": false}`                     | create a list, returns `{"id": "..."}`                            |
| `PATCH /v1/lists/{listId}`                | `{"name": "...", "description": "...", "is_private": true}`                      | update a list (omit fields to leave unchanged)                    |
| `DELETE /v1/lists/{listId}`               | none                                                                             | delete a list                                                     |
| `POST /v1/lists/{listId}/members`         | `{"user_id": "<id>"}`                                                            | add a member to a list                                            |
| `DELETE /v1/lists/{listId}/members/{userId}` | none                                                                          | remove a member from a list                                       |
| `POST /v1/lists/{listId}/mute`            | none                                                                             | mute a list                                                       |
| `DELETE /v1/lists/{listId}/mute`          | none                                                                             | unmute a list                                                     |
| `POST /v1/lists/{listId}/subscription`    | none                                                                             | subscribe to a list                                               |
| `DELETE /v1/lists/{listId}/subscription`  | none                                                                             | unsubscribe from a list                                           |
| `POST /v1/communities/{communityId}/membership` | none                                                                       | join an open community                                            |
| `DELETE /v1/communities/{communityId}/membership` | none                                                                     | leave a community                                                 |
| `POST /v1/dm/conversations/{conversationId}/messages` | `{"text": "..."}`                                                    | send a direct message into a conversation                         |
| `DELETE /v1/dm/conversations/{conversationId}` | none                                                                        | delete (leave) a DM conversation                                  |
| `POST /v1/dm/users/{userId}/messages`     | `{"text": "..."}`                                                                | send a direct message to a user by numeric id; x.com opens the conversation when there is none; 403 when the user does not take the account's messages (nothing is sent), 404 for an id with no account |
| `POST /v1/grok/chat`                      | `{"messages": [{"role": "user", "content": "..."}], "conversation_id": "..."}`   | chat with Grok; omit `conversation_id` to start a new chat        |
| `POST /v1/calls`                          | `{"start": <unix>, "tz": "Europe/Istanbul", "duration_minutes": 30, "title": "...", "description": "...", "rrule": "FREQ=WEEKLY;COUNT=4", "attendee_user_ids": ["<id>"], "guest_emails": ["..."], "notify_by_email": false}` | schedule an X Calls event and get its `id` and `meeting_url`; `start` is unix seconds on a whole minute, `tz` an IANA zone (x.com refuses an unknown one with 400), `duration_minutes` defaults to 60, `rrule` is an RFC 5545 rule without the `RRULE:` prefix |
| `PATCH /v1/calls/{callId}`                | `{"scope": "THIS", "occurrence_start": <unix>, "title": "..."}`                  | change event occurrences: `scope` is `THIS`, `THIS_AND_FOLLOWING` or `ALL`, and every scope but `ALL` needs the occurrence's `occurrence_start` from a calendar read; fields left out stay; `start` needs `tz` and `tz` goes only with `start`; `rrule` `""` stops a repeat; an empty `attendee_user_ids` leaves only your account invited, as the X Calls app does |
| `POST /v1/calls/{callId}/cancellations`   | `{"scope": "THIS", "occurrence_start": <unix>, "notify_by_email": false}`        | cancel event occurrences named as for `PATCH`                     |
| `POST /v1/calls/{callId}/rsvp`            | `{"scope": "ALL", "status": "ACCEPTED"}`                                         | answer an invitation: `ACCEPTED`, `DECLINED` or `TENTATIVE`       |
| `PUT /v1/calls/{callId}/reminder`         | `{"scope": "ALL", "minutes": 15}`                                                | your reminder, 0 to 10080 minutes before the start                |
| `PUT /v1/calls/{callId}/metadata`         | `{"scope": "ALL", "color": "BLUE", "hidden": false}`                             | replace your own color (`GRAY`, `RED`, `ORANGE`, `YELLOW`, `GREEN`, `TEAL`, `BLUE`, `PURPLE`, `MAGENTA` or `""`) and hidden flag |
| `POST /v1/calls/external/rsvp`            | `{"provider": "GOOGLE", "external_id": "...", "status": "ACCEPTED", "all_occurrences": false}` | answer an event of a linked Google or Outlook calendar by the `external` values a calendar read shows |
| `POST /v1/calls/calendars/refresh`        | none                                                                             | ask x.com to read the linked calendars again                      |
| `DELETE /v1/calls/calendars/{provider}`   | none                                                                             | remove the linked `google` or `outlook` calendar                  |
| `PATCH /v1/me/profile`                    | `{"name": "...", "url": "...", "location": "...", "description": "..."}`         | update your profile (omit fields to leave unchanged)              |
| `PUT /v1/me/profile/image`                | `{"image_base64": "..."}`                                                        | set your avatar from base64                                       |
| `PUT /v1/me/profile/banner`               | `{"banner_base64": "..."}`                                                       | set your banner from base64                                       |
| `PUT /v1/me/username`                     | `{"username": "..."}`                                                            | change your @username                                             |
| `PUT /v1/me/password`                     | `{"current_password": "...", "new_password": "..."}`                             | change your password (may rotate the session; re-capture cookies) |
| `POST /v1/me/bookmarks/folders`           | `{"name": "..."}`                                                                | create a bookmark folder (X Premium; 403 for an account without folders); `name` is trimmed, at most 25 UTF-16 code units and not blank |
| `PATCH /v1/me/bookmarks/folders/{folderId}` | `{"name": "..."}`                                                              | rename a bookmark folder; `name` follows the rules above          |
| `DELETE /v1/me/bookmarks/folders/{folderId}` | none                                                                          | delete a bookmark folder; its tweets stay bookmarked              |
| `POST /v1/me/bookmarks/folders/{folderId}/tweets/{tweetId}` | none                                                           | put a tweet in a bookmark folder                                  |
| `DELETE /v1/me/bookmarks/folders/{folderId}/tweets/{tweetId}` | none                                                         | take a tweet out of a bookmark folder                             |
| `POST /v1/me/drafts`                      | `{"text": "..."}`                                                                | save a draft tweet, returns `{"id": "..."}`                       |
| `PATCH /v1/me/drafts/{draftId}`           | `{"text": "..."}`                                                                | replace a draft's text; `text` must not be blank                  |
| `DELETE /v1/me/drafts/{draftId}`          | none                                                                             | delete a draft tweet                                              |
| `POST /v1/me/scheduled-tweets`            | `{"text": "...", "execute_at": <unix>}`                                          | schedule a tweet for a future time                                |
| `PATCH /v1/me/scheduled-tweets/{scheduledTweetId}` | `{"text": "...", "execute_at": <unix>}`                                 | replace a scheduled tweet's text and send time; both are required and `execute_at` must be in the future |
| `DELETE /v1/me/scheduled-tweets/{scheduledTweetId}` | none                                                                   | cancel a scheduled tweet                                          |
| `PUT /v1/me/follow-requests/incoming/{handle}` | none                                                                        | accept a user's request to follow the account; 409 when the user has no pending request |
| `DELETE /v1/me/follow-requests/incoming/{handle}` | none                                                                     | deny a user's request to follow the account; 409 when the user has no pending request |
| `DELETE /v1/me/follow-requests/outgoing/{handle}` | none                                                                     | cancel the account's own pending request to follow a protected user; 409 when there is none |

### Examples

```bash
curl -H "Authorization: Bearer $KEY" http://localhost:8430/v1/users/example_user
curl -H "Authorization: Bearer $KEY" -H "X-Account: example_user" http://localhost:8430/v1/me/home
curl -H "Authorization: Bearer $KEY" -H "X-Count: 100" -H "X-Cursor: $NEXT" \
  -H "Accept: text/csv" http://localhost:8430/v1/users/example_user/followers
```

## API docs (OpenAPI)

`/openapi.json` is generated at startup from the `/v1` route table and the real Go response types (via reflection), so it never drifts from the code: add a route and it appears in the schema. `/docs` serves Swagger UI (vendored, no CDN) against `/openapi.json`. Both are open (no API key), like `/health`.

```bash
curl http://localhost:8430/openapi.json
open http://localhost:8430/docs
```

The documentation site in `docs/` (VitePress) keeps a copy of the document in `docs/public/`. `make test` fails when it differs from the code; regenerate it with `make docs-spec`. Preview the site with `cd docs && npm ci && npm run docs:dev`.

## Admin panel

- **Rotation map**: the account pool drawn as a transit map, with one station per account, an **All operations** line, and one line per operation with a locked account, each lock with its time left. A station's shape gives its state (ready, locked, capped for the day, disabled), and a click opens that account on **Accounts**. A summary counts enabled and capped accounts, locked operations and failed requests of the last 24 hours (5xx answers and x.com errors such as a 429, not the caller's own 4xx mistakes). The map and the summary refresh every 30 seconds. Recent requests are listed below.
- **Accounts**: add, enable, disable and delete accounts; shows each account's state and active per-operation locks (which operations it is cooling down on).
  - **Test cookies** runs one account-scoped read and reports the handle the cookies identify, so a dead cookie surfaces before a user request hits it. A real auth failure disables the account; a transient error or a rate limit leaves it enabled.
  - Each account sends through its own proxy (set when you add it, or with **Proxy** on its row) or, when it has none, through the Settings proxy. Its API calls, media uploads, the cookie check when it is added and the x.com home page loaded with its cookies all go through that proxy. A proxy change applies on the account's next request, with no restart. The panel shows only the scheme, host and port of a proxy, never its user name or password.
- **API keys**: create (shown at the top once, viewable later in the table), toggle and delete keys; set write permission and a bound account.
- **Feeds**: every saved RSS feed with its kind, target, tweet count, owning key and date, and a delete button. The panel cannot show a feed's address, because the server keeps only the hash of its token.
- **Request log**: every `/v1` request (method, path, status, upstream status, latency, account, key, IP, error) with a path filter and paging. Body fields such as search terms are not logged.
- **Query IDs**: refresh each operation's `queryId` live from x.com's web client (the ids rotate on web releases). **Refresh query IDs automatically every hour** in Settings also runs the refresh at startup and then hourly; it is off by default.
  - The refresh reads the main client bundles and every chunk the client loads on demand, where lists, bookmarks, communities, Grok and others live, so it updates every operation the client declares, not only the ones in the main bundle.
  - Overrides persist and win over the embedded `ops.json`, while `variables` stay from `ops.json`.
  - The same refresh reads each operation's `featureSwitches` and adds any flag x.com introduced that `ops.json` lacks (defaulted off), so each request carries the flags the web client sends. x.com answers a request whose features lack a flag with data, not with a stale-features error (code 336).
  - The first refresh after a start downloads all chunks (about 32 MB); the server keeps what it read in memory, so later refreshes download only new chunks. A chunk that fails to download twice stops the refresh, and nothing is stored.
  - The refresh also reads the X Calls app on `call.x.com`, which holds the calendar operations, and the XChat app on `chat.x.com`; when one of them cannot be read, the refresh logs it and keeps the other ids.
  - The refresh needs no account: it reads the web client from `x.com/i/jf/`, which x.com serves without a sign-in. When that page lacks the client, the refresh loads `x.com/home` with the cookies of the first enabled account.
- **Settings**: toggle writes, the public no-auth fallback, new search feeds, the hourly queryId refresh, log retention, the per-account daily request cap, and transport (proxy, User-Agent, TLS client profile, `x-client-transaction-id` override). The TLS client profile (a tls-client `chrome_*` profile name) sets the browser fingerprint; move it to a newer Chrome profile if x.com starts returning Cloudflare 403 blocks. Transport changes apply on restart; writes, fallback, search feeds, hourly queryId refresh, daily cap, accounts and keys apply live.

## Public no-auth fallback (optional)

Off by default. Enable it in Settings (`enable_public_fallback`). When every account is exhausted or cooling down, or an authed read is rejected (401/403), `GET /v1/users/{handle}` (non-numeric) and `GET /v1/tweets/{tweetId}` / `/v1/tweets/{tweetId}/single` fall back to a chain of credential-free tiers, tried cheapest first:

| Tier | Surface | Needs | Serves |
|------|---------|-------|--------|
| 0 | `cdn.syndication.twimg.com` (x.com's own embed endpoint) | nothing | a single tweet |
| 1 | guest GraphQL, token minted from `1.1/guest/activate.json` | nothing | a single tweet, a profile |
| 2 | `api.fxtwitter.com` | nothing | a single tweet, a profile |

Tiers 0 and 1 stay on x.com's own hosts, so the queried id or handle never leaves them. The FxTwitter step is last because it is the only one that discloses the query to a third party. The guest token is cached and re-minted on rejection.

Tier 0 is skipped when its reply cannot stand for the requested tweet. For a retweet id the embed endpoint returns the original tweet, so the chain moves on to tier 1, which returns the retweet. For a long tweet the embed endpoint cuts the text, so tier 1 answers with the full text. A quote tweet also goes to tier 1, because the embed endpoint cuts a long quoted text without saying so.

The thread form returns `{tweet, replies: []}`, because no credential-free tier serves a reply thread. Timelines and search have no fallback at all: x.com serves neither to a logged-out client.

### Other accountless routes

`/v1/users/{handle}/tweets/syndication` is a separate route, not a fallback. It reads the embedded profile timeline x.com serves with no account. That page is a selection x.com picks, not the newest posts: on the pages read, none of the account's newest posts were on it, and its order is not by date. It has one page and no cursor, and it cuts a long post at about 280 characters with no mark. x.com allows 30 reads per 15 minutes from one IP. After x.com refuses, or after the last read of a window, the route answers 429 with `Retry-After` until x.com's reset time and does not ask x.com in that time.

`POST /v1/tweets/{tweetId}/oembed` is also a separate route that uses no account. Its options travel in the JSON body, and an empty body takes x.com's defaults. It returns x.com's oEmbed reply: `html` holds the embed blockquote, `width` is 550 unless `maxwidth` is set, and `height` is always null. For a repost id x.com embeds the original post. x.com silently drops an option value it does not take (for example `Dark` as the theme) and moves a `maxwidth` outside 220 to 550 into that range, so the route checks every option and answers 400 for a bad value without asking x.com. `theme` is `light` or `dark`; `align` is `left`, `right`, `center` or `none`; `maxwidth` is a whole number from 220 to 550; the four flags are JSON booleans. `hide_thread` hides the parent post only when the tweet is a reply.

## Docker

```bash
docker compose up -d --build api      # http://127.0.0.1:8430/admin
docker compose logs -f api
docker compose down
```

The SQLite database is bind-mounted from the repo's `./data`, so it survives `docker compose down`. On Docker Desktop, do not open it from the host (for example with `sqlite3`) while the container runs: SQLite file locks do not cross the bind mount, so the two sides can write at the same time and lose data. Stop the container first, or open a copy of `x-rest-api.db` and `x-rest-api.db-wal`.

The port is published on `127.0.0.1` because the service terminates no TLS and the database holds plaintext cookies and API keys; put a TLS proxy in front to expose it.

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

The compose `test` service builds the Dockerfile's `test` stage and runs `make test` (`go test -count=1`, cache disabled). It publishes no port and needs no cookies.

Live tests call the real x.com and sit behind the `live` build tag, so neither `make test` nor CI runs them. They read the `auth_token` and `ct0` cookies of one account from a `cookie.txt` (JSON cookie export) in the repo root and skip when the file is missing. Every write they make is reversed in the same test. `XAPI_LIVE_MANIFEST=1` runs a queryId refresh first, so the tests send the ids x.com serves today.

```bash
go test -tags live -run TestLiveReads -count=1 -v ./internal/xapi/
XAPI_LIVE_MANIFEST=1 go test -tags live -run TestLiveReads -count=1 -v ./internal/xapi/
```

## Security notes

- Account cookies and API keys are stored in SQLite as plaintext, by design. Keep the database file and its volume private (it is created `0600`).
- The panel serves on the same port as the API. Put the whole service behind TLS and network controls if it is exposed beyond localhost.

## Responsible use

Use this project only with your own accounts or with accounts you are authorized to use. Keep request rates and counts modest. A datacenter IP (for example a VPS) is the strongest flag signal x.com uses, so run from a residential IP or set a residential proxy in Settings, or one per account on the Accounts page.

## Layout

```
cmd/x-rest-api/main.go   entrypoint: port, DB, session, server, graceful shutdown
internal/config          PORT / DB_PATH only
internal/store           SQLite: settings, admins, sessions, accounts, keys,
                         logs, query_ids, account_locks (per-op rotation locks),
                         feeds (saved RSS feeds, token hash only)
internal/xapi            shared transport (Session) + per-account client, parsers,
                         ops.json, x-client-transaction-id generator,
                         credential-free read tiers (syndication, guest, FxTwitter)
internal/openapi         OpenAPI generator (reflection-based schema + spec)
internal/server          /v1 router, API-key + logging middleware, query guard,
                         rotation pool, saved feeds, /openapi.json, vendored Swagger UI /docs
internal/server/admin    htmx admin panel and rotation map (templates + static, go:embed)
```

## License

MIT. See [LICENSE](LICENSE).
