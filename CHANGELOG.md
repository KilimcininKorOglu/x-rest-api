# Changelog

All notable changes to this project are documented here.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- **Backups:** the server copies its database once a day into `backups/` beside it and keeps the newest 7 copies (**Daily backups to keep** in Settings, 0 turns them off). `x-rest-api backup <file>` takes a copy while the server runs, and `x-rest-api restore <file>` checks a copy and puts it back, keeping the replaced database under a new name
- **Admin password:** Settings changes the password after asking for the current one, and **Sign out other sessions** ends the sessions of every other browser. `x-rest-api reset-admin` removes an admin whose password is lost, so that `/admin/setup` creates a new one; accounts, keys, feeds and settings stay
- **Metrics:** `GET /metrics` reports requests, x.com errors, account states, queryId refreshes and process state in the Prometheus text format. It needs a Bearer API key, like `/v1`. The Metrics guide lists the series, a scrape configuration and suggested alerts
- **Error codes:** a failure carries a `code` beside its `message`, such as `account_disabled` or `rate_limited`, so a client no longer reads the message to tell two causes of one status apart. The v1 guide lists every code
- **Request ids:** every reply has an `X-Request-Id` header, and the request log in the admin panel shows the same id and finds a request by it. The server makes the id and ignores one a client sends; before, a client's value went into the access log unchecked
- **Audit log:** a new panel page lists every change made in the panel and every sign-in, failed sign-in and sign-out, with the time, admin, client IP, target and the value before and after. A change that cannot be recorded does not happen. The log holds no password, cookie, API key or proxy credential, and keeps the newest 10,000 records
- **Readiness:** `GET /ready` answers 503 when the database does not answer, while `/health` still only shows that the process runs. `x-rest-api healthcheck` asks it from the command line, and `docker-compose.yml` uses that command as the health check of the container
- **Compression:** `/v1`, feeds, `/openapi.json`, `/docs` and the panel's assets are sent with gzip to a client that accepts it, so the API document takes 20 KB instead of 294 KB. The panel's pages stay uncompressed, because they hold a secret form token

### Changed
- **Breaking:** an API key bound to an account can use only that account. A request that names another one in `X-Account` gets 403; before, it ran as the named account. Deleting an account now disables the keys bound to it, which before lost their binding and stayed enabled. Check **API keys** for a key that shows no bound account and should have one
- **Breaking:** a write refuses a JSON body with an unknown field or with anything after the JSON value, as the reads already do. Before, a misspelled `reply_to` was ignored and the reply went out as a tweet of its own
- Every write body has a size limit: 64 KiB, 1 MiB for `POST /v1/tweets/long` and `POST /v1/grok/chat`, and 8 MiB for `PUT /v1/me/profile/image` and `PUT /v1/me/profile/banner`. A larger body is 400
- **Breaking:** `POST /v1/users/latest-tweets` can answer a part of its users. When the accounts run out of requests midway, the reply is a 200 with the tweets read so far, and the users left are named in the `X-Unread-Users` header and in `unread_users`. Before, the whole batch started again on the next account and ended in an error, so more than 50 users never worked. An unknown handle is now skipped, as an unknown id already was; before, it made the whole request a 404
- A 429 or a 503 carries `Retry-After` when the wait is known: the time to x.com's reset, or until the first account comes free. Feed addresses send it too. Before, only the syndication timeline did
- An `X-Account` that names no stored account gets 400. Before, it got a 503 with a database error, or public data when the public fallback was on
- **Breaking:** a disabled account serves no request. A read or write that names it in `X-Account` or through a bound key gets 403, and nothing is sent to x.com. Before, only the rotation skipped it, so a banned account stayed in use
- A rate limit (code 88) no longer disables an account whose 15-minute budget is not used up. The account rests on that operation for 15 minutes and the next account takes the request. An account disabled earlier with the reason `x.com code 88` stays off until you enable it in the panel
- A read that names a user by handle skips an account that rests on the handle lookup (`UserByScreenName`), not only one that rests on the read itself. When every account rests on the lookup, the read is a 503 with `Retry-After` and nothing is sent to x.com. Before, it was sent and came back as a 429. A read by numeric id is not affected
- **Breaking:** the daily request cap holds for every read. A read that names an account at its cap, in `X-Account` or through a bound key, gets a 429 with the code `daily_limit` and `Retry-After`. The cap counts a read when it is sent, so parallel requests cannot pass it, and a read that ends in an error counts too. Before, only the rotation checked the cap. A cap of 0, the default, changes nothing
- A request whose API key cannot be looked up, because the database fails, gets a 503. Before, it got the 401 of an invalid key
- A read stops when its client closes the connection, so it uses no more x.com requests. The request log and `/metrics` show it with status 499. A write is never cut, because x.com may already have carried it out
- A stopping server waits up to 10 seconds for running requests, ends the reads that take longer with a 503, and closes its database only after a running queryId refresh, backup or log cleanup has ended. `docker-compose.yml` gives it 30 seconds; set `stop_grace_period: 30s` in a Compose file of your own. A queryId refresh now saves all its ids or none. Before, a stop in the middle of a refresh could save a part of them
- `POST /v1/media` refuses a file over 512 MiB with a 400. Before, the server cut the file at 512 MiB and uploaded the broken part under a 201
- **Breaking:** `POST /v1/media` reads the media type from the content of the file and ignores the `Content-Type` of the form part. It accepts JPEG, PNG, GIF, WebP, BMP, MP4 and MOV; any other file is a 400 and is not sent to x.com. Before, a client that named no type uploaded media that a tweet could not attach
- **Breaking:** the `text` of a tweet is what its author typed, in JSON, CSV and RSS. Before, a short tweet came with `&amp;`, `&lt;` and `&gt;` as x.com sends it, while a long one came without. A client that puts `text` into HTML must escape it. The raw reply form is unchanged
- **Breaking:** in CSV, a text cell that starts with `=`, `+`, `-`, `@`, a tab or a line break gets a leading `'`, so a spreadsheet opens it as text. Before, a tweet or a profile name could run as a formula in the reader's spreadsheet. A script that needs the text unchanged reads JSON
- An unknown `/v1` path (404), a wrong method (405) and a feed read that fails on the server answer with the same JSON error body as every other failure, and a 405 names every allowed method in `Allow`. Before, they sent plain text, nothing or a body of another form. An unknown `/admin` address is a page of the panel
- **Breaking:** a failure of the server itself, such as a failed database statement, is a 500. Before, creating, listing or deleting a feed answered it with a 502, as if x.com had failed
- **Breaking:** the server log has a new form: one `key=value` line per event on stdout, with `time`, `level` and `msg`, and with `request_id` when the event belongs to a request. A request line has `method`, `uri`, `remote_ip`, `status`, `bytes` and `duration_ms`, and its level is `ERROR` for a 5xx. Before, the lines had no level, and some went to stderr. Adjust a script that reads the log

### Security
- An error reply no longer carries the text of a database, connection or parser error, which could name tables, file paths or the address of a proxy. The request log keeps the full text, and x.com's own error messages still reach the caller
- The server builds with Go 1.27.5 or later, and the Docker image uses it. Go 1.27.4 has known flaws in its HTTP, multipart and JSON code that let a request use too much memory or CPU
- The request log keeps only requests that have a valid API key. Before, every refused request added a row, so anyone who reached the port could fill the disk. Refused requests still show in the access log on the standard output and in `/metrics`
- The first-run setup asks for a one-time setup code that the server writes to its log. Before, whoever reached a new server first could create the admin. A server that already has an admin is not affected
- The admin panel reads at most 64 KiB of a form and no file upload. Before, a client without a sign-in could send a large upload that the server kept in memory and in temporary files
- Password guesses on the admin panel are limited per client address. From the fifth wrong password on, the address waits 30 seconds, then twice as long after each further one, up to 15 minutes, and gets a 429 with `Retry-After` meanwhile. Behind a reverse proxy all clients share one address

## [2.5.0] - 2026-12-13

### Added
- **X Calls calendar:** read the account's and a user's scheduled calls, search invitees, schedule, update and cancel events, RSVP, set reminders, and link or unlink Google and Outlook calendars. The separate X Calls app is scanned for queryIds
- **XChat status:** `GET /v1/users/{handle}/xchat` reports whether a user has XChat set up and the viewer-relative chat permissions, without key material; the XChat app is scanned for queryIds
- **Saved RSS feeds:** `POST /v1/feeds` saves a user, list or search feed and answers its address `/feeds/{token}` once; `GET /v1/feeds` lists the key's feeds and `DELETE /v1/feeds/{feedId}` deletes one. A feed reads x.com at most once per 5 minutes, never logs its token and stops when its key is disabled or deleted. The admin Feeds page lists and deletes feeds without showing their addresses
- **More reads:** trends by place and the place list/closest lookup, tweet oEmbed embeds, the syndication profile timeline, followers-you-know, list memberships, muted accounts, topics, posts-only (including the popular order), article tweets, Community Notes, AI trends and stories, and community post search
- **More writes:** follow requests (accept, deny, cancel), DMs to a user by id, posting in a Community, polls, reply settings, editing drafts and scheduled tweets, bookmark folders, tagging users in media, media alt text, and Community Notes writes
- **Richer models:** the viewer's relationship to each user, parody/commentary/fan labels, professional account type and category, syndication media, quotes, entities, cards and alt text, and the `trend_id` of an AI story
- **Transport and accounts:** Chrome client hints and fetch metadata, resumed TLS sessions with a User-Agent that names the matching Chrome, a proxy and cookie jar per account, a per-operation rate-limit reserve, and suspended-account detection in the admin account test
- **Admin and refresh:** the Feeds page, a queryId refresh that reads `x.com/i/jf/` without an account, scans of the X Calls and XChat apps, an opt-in hourly queryId refresh, and an opt-in for new search feeds

### Changed
- **Breaking:** `/v1` takes no query string. A `/v1` or `/feeds` request whose URL has one, a bare `?` included, gets 400 `query strings are not accepted`. Inputs go in the path, in headers or in a JSON body of at most 64 KiB
- **Breaking:** paging moves to headers: `X-Count` replaces `?count=` and `X-Cursor` replaces `?cursor=`; the next cursor comes back in `X-Next-Cursor` on every reply form and in `next_cursor` in JSON. A bad `X-Count` is 400 naming the largest value, where `?count=` was silently clamped
- **Breaking:** `Accept` picks the reply form: `text/csv` replaces `?format=csv`, `application/vnd.x-rest-api.raw+json` replaces `?raw=true`, and `application/rss+xml` gives a tweet list as RSS. A form the route does not offer is 406
- **Breaking:** reads that take more than ids are `POST` with a JSON body:
  - `GET /v1/search` is `POST /v1/tweets/search`, `GET /v1/search/people` is `POST /v1/users/search`, `GET /v1/search/community-posts` is `POST /v1/communities/tweets/search`, `GET /v1/communities/search` is `POST /v1/communities/search`; the search filters are body fields, and list filters such as `from` and `hashtags` are JSON arrays
  - `GET /v1/users/by` is `POST /v1/users/lookup`, `GET /v1/users/resolve` is `POST /v1/users/identities`, `GET /v1/users/latest` is `POST /v1/users/latest-tweets`, `GET /v1/tweets/by` is `POST /v1/tweets/lookup`
  - `GET /v1/jobs/search` is `POST /v1/jobs/search`, `GET /v1/jobs/locations` is `POST /v1/jobs/locations/search`
  - `GET /v1/tweets/{id}/oembed` is `POST /v1/tweets/{tweetId}/oembed`; its flags are JSON booleans
  - `GET /v1/analytics` is `POST /v1/me/analytics`, `GET /v1/analytics/overview` is `POST /v1/me/analytics/overview`
  - `GET /v1/calls` is `POST /v1/calls/search`, `GET /v1/users/{handle}/calls` is `POST /v1/users/{handle}/calls/search`, `GET /v1/calls/people` is `POST /v1/calls/people/search`, and `DELETE /v1/calls/{id}?scope=…` is `POST /v1/calls/{callId}/cancellations` with a body
- **Breaking:** an optional selector is a path segment:
  - `/v1/tweets/{id}/replies?sort=` is `/replies` (relevance) and `/replies/{sort}`
  - `/v1/tweets/{id}/translation?lang=&source=` is `/translation` and `/translation/{lang}` (Google) and `/grok-translation` and `/grok-translation/{lang}` (Grok); `/v1/users/{handle}/translation?lang=` is `/translation` and `/translation/{lang}`
  - `/v1/users/{handle}/posts-only?sort=popular` is `/posts-only/popular`
  - `/v1/trends?category=` is `/v1/trends` and `/v1/trends/categories/{category}`; `/v1/trends/ai/{id}/posts?tab=latest` is `/posts/latest`; `/v1/trends/stories?topic=` is `/v1/trends/stories/{topic}`
  - `/v1/trends/place/{woeid}?exclude=hashtags` is `/v1/trends/locations/{woeid}/without-hashtags`, and `/v1/trends/locations/closest?lat=&long=` is `/v1/trends/locations/closest/{lat}/{long}`
- **Breaking:** the account's own data moves under `/v1/me`: `/v1/account/me` is `/v1/me`; `/v1/account/profile`, `/image` and `/banner` are under `/v1/me/profile`; `POST /v1/account/username` and `POST /v1/account/password` are `PUT /v1/me/username` and `PUT /v1/me/password`; `/v1/home` is `/v1/me/home` and `/v1/home?chronological=true` is `/v1/me/home/following`; `/v1/bookmarks`, `/v1/bookmarks/folders`, `/v1/mutes`, `/v1/blocks`, `/v1/notifications`, `/v1/drafts`, `/v1/lists` (read) and `/v1/spaces/live` are under `/v1/me`; `/v1/scheduled` is `/v1/me/scheduled-tweets`; `/v1/suggestions?creator_only=true` is `/v1/me/suggestions/creators`; `/v1/users/{handle}/articles?lifecycle=` is `/v1/me/articles` and `/v1/me/articles/drafts`
- **Breaking:** follow requests live under `/v1/me/follow-requests`: accept is `PUT /incoming/{handle}`, deny is `DELETE /incoming/{handle}`, and cancelling the account's own request is `DELETE /outgoing/{handle}`
- **Breaking:** a toggle is one path: `POST /v1/tweets/{id}/unlike` is `DELETE /v1/tweets/{tweetId}/like`; `/v1/lists/{id}/subscribe` is `/subscription` and `/v1/communities/{id}/join` is `/membership`
- **Breaking:** renamed routes: `POST /v1/notes` is `POST /v1/tweets/long`, `/v1/tweets/{id}/result` is `/single`, `/v1/lists/by-slug?owner=&slug=` is `/v1/users/{handle}/lists/{slug}`, `/v1/users/{handle}/lists/memberships` is `/list-memberships`, `/v1/communities/{id}/hashtag/{tag}` is `/hashtags/{tag}` and `/v1/trends/place/{woeid}` is `/v1/trends/locations/{woeid}`
- Path parameters are named after their resource (`{tweetId}`, `{listId}`, `{communityId}`, `{noteId}`, ...) in the API reference; the values they take do not change
- The request log no longer shows search terms, because they travel in the body
- Search feeds are opt-in: `POST /v1/feeds` with `kind: "search"` answers 403 until **Allow new search feeds** is enabled in Settings, because x.com watches `SearchTimeline` for automated polling. Saved search feeds keep working
- The embedded GraphQL queryIds are refreshed from x.com's current web client for 58 operations, including `SearchTimeline`, `TweetDetail`, `HomeTimeline` and `UserTweets`
- The queryId refresh loads the web client from `x.com/i/jf/` without an account; `x.com/home` with the first enabled account is only a fallback
- Only `chrome_` TLS profiles are accepted, because the headers name Chrome; the default profile resumes TLS sessions and its User-Agent names the Chrome whose handshake it matches
- Each account sends through its own proxy and cookie jar; a read rotates past an account whose transport fails, and leaves a per-operation rate-limit reserve unused

### Removed
- **Breaking:** the RSS routes `/v1/users/{handle}/rss`, `/v1/lists/{id}/rss` and `/v1/search/rss`. Save a feed with `POST /v1/feeds` instead, or ask a tweet list route for `Accept: application/rss+xml` with an API key

### Fixed
- A GraphQL reply with errors and no data is an error, not an empty 200: codes 34/144/441 and a named `NotFound` become 404, `FailedPrecondition` 409, `InvalidArgument` 400, and a `Permissions` error 403; raw replies and writes follow the same rule
- Paging asks x.com for whole pages, ends the cursor after the last page and no longer skips records; raw replies on list routes return x.com's reply instead of a parsed list
- Unknown list, community, tweet and handle ids answer 404 without locking the account; a non-numeric id is 400 on reads and writes
- Search, trends and article tweets send the variables x.com expects: an invalid search is 400 and padded trend ids return data
- Syndication skips retweets, long tweets, quotes and replies that name another tweet, so the fallback never returns the wrong tweet
- Suspended accounts are disabled on x.com code 64; a timed-out account moves the read to another account; a read with an unknown list or an unclassified empty reply no longer becomes a false 404

## [2.0.0] - 2026-12-08

### Removed
- **Breaking:** the `/2` X API v2 compatible layer, its `/openapi-v2.json` document and its documentation pages. Every `/2` operation has a `/v1` route over the same call; for example `/2/users/me` is `/v1/account/me`, `/2/dm_events` is `/v1/dm/inbox`, and `/2/users/{id}/timelines/reverse_chronological` is `/v1/home?chronological=true`. `/v1` is now the only API

### Added
- Vote in a tweet's poll with `POST /v1/tweets/{id}/vote`
- Grok translations: `GET /v1/tweets/{id}/translation?source=grok`, a user's profile description at `GET /v1/users/{handle}/translation`, and the community note a tweet shows at `GET /v1/tweets/{id}/note-translation`
- Tweets carry the English Grok translation x.com attaches to some tweets and to their community note (`grok_translation`, `community_note_translation`)
- Tweets carry `possibly_sensitive`, `edit_control` (every version id, the edit window and the edits left), `reply_settings` and the `community_id` of the Community they were posted in
- Tweets carry `viewer_liked`, `viewer_retweeted` and `viewer_bookmarked` for the account that served the read
- Ads in timelines are marked with `promoted` and `advertiser_screen_name`
- The reply list of `/v1/tweets/{id}` keeps deleted and withheld replies with the `tombstone` text x.com shows in their place

### Changed
- The README and the documentation site describe the lazy chunk scan of the queryId refresh, the live tests and `XAPI_LIVE_MANIFEST`
- Live tests can refresh queryIds and feature flags from x.com before they run
- A project pre-commit hook checks formatting, function complexity, leaked cookies or keys, and `go mod tidy`

### Fixed
- The queryId refresh also reads the lazy client chunks, where about half of the operations live, and reads exponent-form chunk ids
- An unknown queryId triggers a queryId refresh instead of a transaction key rebuild, and automatic refreshes run at least 15 minutes apart
- The transaction key is rebuilt when x.com refuses an id, and the rebuild no longer blocks requests that use the current key
- Paging stops when x.com repeats a cursor or a search cursor moves only its page counter, and reads the cursor of a replaced entry
- An account whose search x.com refuses is rested for search, and a timed-out reply is retried on another account
- An upstream error is never answered with a 2xx or 3xx status
- `/thread` returns the author's self-thread; `/v1/tweets/{id}`, `/thread` and `/replies` answer 404 for a missing or withheld tweet, and a vote on a missing tweet answers 404
- An empty list result is written as `[]` instead of `null`
- Unreadable rate-limit headers, poll counts and transaction key numbers no longer turn into zeros
- Read, write and close errors of the store, HTTP cache, uploads, CSV bodies, admin pages and shutdown are reported instead of dropped
- The admin log pager reads a bad page number as page 1

## [1.2.0] - 2026-12-08

### Added
- The admin panel is redesigned around a rotation transit map that shows which accounts are capped, disabled or locked on each operation
- A new logo: two crossing transit lines
- A documentation site (VitePress) with Scalar API reference pages and guides in English and Turkish, published to GitHub Pages
- The `/v1` OpenAPI document describes authentication and response envelopes and groups operations by resource; the site's OpenAPI copies are generated from the code and checked by the tests
- Translate a tweet into English, or into another language with `?lang=`
- Save and delete draft tweets, and read saved drafts
- Join and leave a community, and search communities with `next_cursor` paging
- Subscribe to and unsubscribe from a list, and read a list's subscribers and a user's owned lists
- Pin and unpin a tweet on the profile
- Users carry the website set in their profile
- Analytics requests every metric when none is named
- The dashboard counts the failed requests of the last 24 hours

### Changed
- Every admin panel POST requires a CSRF token, and sign-out is POST only
- 28 embedded queryIds are updated from the live x.com client bundle
- The README, the security notes and the product notes describe the new panel, the documentation site and `DB_PATH`; examples use synthetic handles and ids
- `.dockerignore` keeps the documentation site and agent files out of the image, the Dockerfile builds without BuildKit, and the compose project name is pinned to `x-rest-api`
- A scheduled workflow deletes leftover build artifacts and the caches of deleted branches
- Broader tests for log retention, CSRF tokens on forms, lock bar scaling and live reads

### Fixed
- Security: `github.com/klauspost/compress` and `golang.org/x/net` are upgraded to releases that fix GO-2026-6865 and GO-2026-6860
- Admin panel layout: tables stack by panel width instead of scrolling, every gap sits on the 8px grid, timestamps show the time over the date, logged requests and operation names wrap between words, and lock bars share one scale per page
- Delete asks for confirmation without JavaScript and keeps the Delete button in place
- The dashboard's failed requests include x.com errors passed on as 4xx answers
- The rotation map draws no line for a lock held only by a capped or disabled account
- An expired panel session answers htmx requests with `HX-Redirect` instead of a 302
- Rotation stops when the daily cap cannot be read, and the panel counts ready accounts with the same rule
- Panel forms refuse bad ids, bad numbers and bound accounts; pages fail on store read errors instead of showing empty views; a failed settings save is reported
- Settings describes the real public fallback chain
- The server stops at startup when settings, query ids or an OpenAPI document cannot be read or built
- `make vet` and `make test` skip the Go packages under `docs/node_modules`
- The `/2` docs describe reads and writes with their auth and envelope, and list `list.fields` and `space.fields`
- Translating a tweet that does not exist answers 404
- The User-Agent matches the TLS profile in use
- The `/2` user `url` is the profile website
- User fields x.com moved out of `legacy` are read again
- Analytics sends a granularity and metric list x.com accepts
- Community member and moderator lists parse again
- The transaction id accepts a non-hex ondemand hash, refuses an ambiguous one, and retries a failed key build after a minute
- x.com/home loads with an enabled account's cookies; client pages that are not 2xx are rejected; a queryId refresh fails when a client bundle cannot be fetched
- A failed account lock write is logged instead of discarded

## [1.1.4] - 2026-09-12

### Added
- `/2` accepts `tweet.fields=is_ai`, so a v2 client can read the AI-generated media label

## [1.1.3] - 2026-09-12

### Added
- Tweets x.com labels "Paid partnership" carry an `is_paid_partnership` flag on `/v1`
- `/2` accepts `tweet.fields=is_paid_partnership` as an extension of the X API v2 field set

## [1.1.2] - 2026-09-11

### Added
- SVG site icon served at `/favicon.svg`, reused as the logo on the sign-in and setup cards
- ETag revalidation with 304 Not Modified for the embedded assets, the OpenAPI specs and the docs shell
- Cache-Control on every route: `public, max-age` for assets and specs, `no-store` for the panel, `/v1`, `/2` and `/health`
- Content-hashed asset URLs, so a rebuilt stylesheet or script reaches the browser without a manual refresh
- Numbered pagination on the request log, with the record range, the filtered total and a page-size selector
- An account is stored under the x.com handle its cookies report, read at creation and refreshed by the account test

### Changed
- A GET route now answers HEAD as well; an unregistered HEAD previously returned 405
- The add-account form takes only the cookies, because the label comes from the handle

### Fixed
- The log and key tables no longer overflow their card; long paths, errors and keys wrap inside their cell

## [1.1.1] - 2026-09-10

### Added
- Community notes proposed on a tweet are exposed on the tweet model
- Tweets whose media x.com labels AI-generated now carry that flag
- A ready-to-play url sits beside the video variant list
- On-demand cookie check for an account from the admin panel
- Credential-free tiers allow reads without a configured account
- Broadcast and community media/hashtag read endpoints

### Changed
- The builder image is pinned to the exact `go.mod` floor
- Every function is brought under the cyclomatic complexity limit
- Docker compose stack ships with a containerised test service
- README documents the `/2` layer and the new `/v1` endpoints
- MIT LICENSE file added to the repository
- Tests prove every url the parsers emit is absolute

## [1.1.0] - 2026-09-03

### Added
- X API v2 compatible `/2` surface: field-selection and envelope mapping layer plus read endpoints
- `/2` recent tweet search at `/2/tweets/search/recent`
- `/2` write scaffolding with POST/DELETE `/2/tweets`
- `/2` like and retweet write endpoints
- `/2` follow and unfollow write endpoints
- `/2` engagement and user-graph read endpoints
- `/2` bookmark and mute endpoints
- `/2` list read and write endpoints
- `/2` direct-message endpoints
- `/2/spaces/{id}` with typed Space parsing
- Account analytics overview endpoint
- Replies-only and reposts user timeline endpoints
- Explore For You trends endpoint
- Personalized sidebar trends endpoint
- Long-form Articles read endpoint and the Article embedded in a tweet
- Hashflags and live-spaces read endpoints
- Hide-reply endpoints (ModerateTweet/UnmoderateTweet)
- Quote-tweets and mentions endpoints
- Authenticated-user profile on `/v1` and `/2`
- Blocked-accounts list on `/v1` and `/2`
- Block and unblock over REST 1.1 on `/v1` and `/2`
- Bulk latest-tweet endpoint and handle lookup on `/users/by`
- id<->username resolver endpoints
- `author_id` and `in_reply_to_user_id` exposed on Tweet

### Changed
- Serve a separate OpenAPI document for the `/2` surface
- Report missing ids in v2 batch lookups as partial errors
- Anonymize captured test fixtures with synthetic data
- Feed the CHANGELOG section to GoReleaser as release notes

### Fixed
- Bump the Go toolchain floor to 1.26.6
- Clear gosec and golangci-lint findings
- Read user counts and bio from the newer GraphQL schema

## [1.0.0] - 2026-09-02

### Added
- REST API over x.com's private GraphQL surface with an htmx admin panel, multi-account cookie rotation, API keys, and request logging
- Quote tweets and media attachment on tweet creation
- User discovery reads: suggestions, affiliates, own lists, and analytics
- List management writes and parsed list metadata
- Resolve a list by owner handle and slug (ListBySlug)
- X Jobs reads: search, details, and locations
- Direct message reads, conversation delete, and message send
- Profile and account management writes
- User mute/unmute endpoints
- Grok chat endpoint
- Space live stream status endpoint
- Configurable TLS client profile and User-Agent from Settings
- Central version constant surfaced in OpenAPI and the /health response

### Fixed
- Send x-client-transaction-id on every request, so hardened ops stop returning 404
- Align the CreateRetweet queryId with the live web client
- Bump the TLS profile to chrome_146 to clear a Cloudflare block on by-rest-id lookups

### Changed
- Add GitHub Actions CI and a GoReleaser release workflow
- Expand the live smoke test suite and endpoint documentation
