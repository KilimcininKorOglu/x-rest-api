# Changelog

All notable changes to this project are documented here.
The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.0.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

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
