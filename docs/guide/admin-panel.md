# Admin panel

The admin panel is at `/admin`, on the same port as the API. The first visit shows a setup page that creates the admin account. It asks for the setup code from the server log, see [Security](./security#first-run-setup). Every later visit asks for its username and password.

On a wide screen the pages are listed in a rail on the left. On a phone they are under the **Menu** button at the top, and tables turn into one card per row.

## Rotation map

The first page draws the account pool as a transit map. Each account is a station, in account id order. The **All operations** line shows every account. Below it, each operation that has a locked account gets its own line, coloured by the kind of operation (search, users, timelines, tweets and others).

A station's shape gives its state, so it reads without colour:

| Shape           | State                                               |
|-----------------|-----------------------------------------------------|
| Filled dot      | Ready                                               |
| Ring            | Locked on that operation                            |
| Half-filled dot | Daily request cap reached; rests until midnight UTC |
| Struck ring     | Disabled                                            |

A locked station shows the account, the time left and the time it unlocks. Its bar is as long as the time left: every bar on the page uses one scale, the longest running lock rounded up to 15 minutes. Capped and disabled accounts are named on the **All operations** line only. A lock held by a capped or disabled account draws no line, because rotation does not use those accounts for any operation.

Click a station to open that account's row on **Accounts**.

Above the map, a summary counts the enabled accounts, the accounts capped today, the locked operations and the failed requests of the last 24 hours. A failed request is one the server answered with a 5xx status or one x.com answered with an error, such as a 429 rate limit. A 4xx the server gave without asking x.com, such as a bad API key, is the caller's mistake and is not counted. The map and the summary refresh every 30 seconds, and the time of the last refresh ends the summary. A legend of the station shapes sits between the summary and the map. The 10 most recent requests are listed below.

## Accounts

Add an account with its `auth_token` and `ct0` cookies. The panel reads the account's handle from the cookies and stores the account under it; that handle is the label for `X-Account`. x.com refuses a user name and password sign-in from the server, so the panel has no password form. The add form tells where a browser keeps the two cookies: in the developer tools, under Application (Chrome, Edge) or Storage (Firefox), then Cookies and `https://x.com`.

Each row shows the account's state, any error x.com reported, its **Locked operations** with the time left on each, and its last use.

**Test cookies** runs one account-scoped read and reports the handle the cookies belong to, so a dead cookie shows up before a user request hits it. A real authentication failure disables the account. A temporary error or a rate limit leaves it enabled.

## API keys

Create, enable, disable and delete keys. A new key is shown at the top of the page after it is created, and it stays visible in the table. Each key can have write permission and a bound account. See [Authentication](./authentication).

## Feeds

Every saved RSS feed: its kind (user, list or search), its target, the tweets per read, the key that owns it and the date it was saved. **Delete** removes a feed after a confirmation; its address answers 404 from then on. The page cannot show a feed's address, because the server keeps only a hash of its token. See [Feeds](./v1#feeds).

## Request log

Every `/v1` request that has a valid API key, with its method, path, status, x.com status, latency, account, key, client IP, request id and error. The request id is the `X-Request-Id` of the reply. A request without a valid key, or refused for its query string, shows only in the access log that the server writes to its standard output. Filter by a part of the path or by a whole request id, and page through the records. Body fields, such as search terms, are not logged. A feed read is logged as `/feeds/` with the feed's id, never with its token.

The server log on the standard output has one `key=value` line per event, with `time`, `level` (`INFO`, `WARN` or `ERROR`) and `msg`. A line about a request also has `request_id`, so the id of a failed reply finds the cause there:

```bash
docker compose logs api | grep request_id=0123456789abcdef
```

## Audit log

Every change made in the panel: the time, the admin, the action, its target, the value before and after, and the client IP. It covers accounts, API keys, feeds, settings, cookie tests, queryId refreshes, password changes and ended sessions, and also the first setup, every sign-in, failed sign-in and sign-out. A failed sign-in shows the username only when it is the admin's, because a password is sometimes typed into the wrong field. An attempt refused during a wait is not recorded. The log never holds a password, a cookie or an API key, and it shows a proxy without its user name and password.

A change and its record are saved together, so a change that cannot be recorded does not happen. A cookie test and a queryId refresh are recorded after they ran. When that fails, the panel says so. The log keeps the newest 10,000 records, at most 1,000 of them failed sign-ins, and `reset-admin` does not clear it.

## Query IDs

x.com identifies each GraphQL operation by a query id that changes with its web releases. **Refresh from x.com** reads the current ids from x.com's client bundles and from every chunk the web client loads on demand, such as lists, bookmarks, communities and Grok, and stores them. A stored id wins over the one built into the binary. **Refresh query IDs automatically every hour** in Settings runs the same refresh at startup and then hourly; it is off by default.

The first refresh after a start downloads all chunks, about 32 MB. The server keeps what it read from each chunk in memory, so a later refresh downloads only the chunks x.com added since. If a chunk fails to download twice, the refresh stops and stores nothing.

The refresh also reads the X Calls app on `call.x.com` and the XChat app on `chat.x.com`, because the calendar and XChat operations are in none of the web client's chunks. When one of them cannot be read, the refresh logs it and keeps the other ids.

The refresh also reads each operation's feature flags and adds the ones the binary does not know yet, so each request carries the flags the web client sends. x.com answers a request that lacks a flag with data, not with a stale-features error (code `336`). A code `336` starts a refresh by itself.

The refresh needs no account. It reads the client bundle list from the page `x.com/i/jf/`, which x.com serves without a sign-in. When that page does not carry the bundle list, the refresh loads `x.com/home` with the cookies of the first enabled account, because x.com serves the bundle list on that page only to a logged-in browser.

## Settings

Below the settings, **Admin password** changes the password and **Sign out other sessions** ends the sessions of every other browser. See [Security](./security#change-the-admin-password).

| Setting                                    | Effect                                                                                                                                                                                                                                                                                                                                                                 | Applies                    |
|--------------------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|----------------------------|
| Allow write requests                       | Allows write endpoints. Off by default.                                                                                                                                                                                                                                                                                                                                | Immediately                |
| Allow the public no-account fallback       | See [Public fallback](./accounts#public-fallback). Off by default.                                                                                                                                                                                                                                                                                                     | Immediately                |
| Allow new search feeds                     | Lets `POST /v1/feeds` save a search feed. Off by default because x.com watches `SearchTimeline` for automated polling; saved search feeds keep working.                                                                                                                                                                                                                | Immediately                |
| Refresh query IDs automatically every hour | Runs the queryId refresh at startup and then hourly. Off by default; the first refresh downloads x.com's client chunks.                                                                                                                                                                                                                                                | At the next hourly check   |
| Log retention in days                      | Days to keep request logs. `0` keeps them forever.                                                                                                                                                                                                                                                                                                                     | At the next hourly cleanup |
| Daily request cap per account              | Reads per account per UTC day. `0` means no cap. See [Daily cap](./accounts#daily-cap).                                                                                                                                                                                                                                                                                | Immediately                |
| Daily backups to keep                      | How many daily copies of the database stay on disk. 7 by default; `0` takes none. See [Backup and restore](./backup).                                                                                                                                                                                                                                                  | At the next hourly check   |
| Proxy URL                                  | Sends every x.com request through this proxy.                                                                                                                                                                                                                                                                                                                          | After a restart            |
| User-Agent override                        | Replaces the default User-Agent. Leave empty to match the TLS profile. The `sec-ch-ua` headers follow its Chrome version and OS; a User-Agent of another browser (Firefox, Edge, Opera) sends no `sec-ch-ua` headers.                                                                                                                                                  | After a restart            |
| TLS client profile                         | The browser fingerprint of x.com requests. Only `chrome_` profiles are accepted, because the User-Agent and `sec-ch-ua` headers name Chrome. Leave empty for the default, which resumes TLS sessions as Chrome does; a profile without `_PSK` in its name never resumes them. Move to a newer Chrome profile when x.com starts answering with Cloudflare `403` blocks. | After a restart            |
| x-client-transaction-id override           | Leave empty to generate the header at runtime.                                                                                                                                                                                                                                                                                                                         | After a restart            |
