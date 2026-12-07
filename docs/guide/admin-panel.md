# Admin panel

The admin panel is at `/admin`, on the same port as the API. The first visit shows a setup wizard that creates the admin account. Every later visit asks for its username and password.

## Dashboard

Counts of accounts, keys and requests, and the most recent requests.

## Accounts

Add an account with its `auth_token` and `ct0` cookies. The panel reads the account's handle from the cookies and stores the account under it; that handle is the label for `X-Account`.

The table shows each account's status, last use and **locked ops**: the operations the account is cooling down on.

**Test** runs one account-scoped read and reports the handle the cookies belong to, so a dead cookie shows up before a user request hits it. A real authentication failure disables the account. A temporary error or a rate limit leaves it enabled.

## API Keys

Create, enable, disable and delete keys. A new key is shown once and can be viewed later. Each key can have write permission and a bound account. See [Authentication](./authentication).

## Logs

Every `/v1` and `/2` request with its method, path, status, x.com status, latency, account, key, client IP and error. Filter by path and page through the records.

## Query IDs

x.com identifies each GraphQL operation by a query id that changes with its web releases. **Refresh** reads the current ids from x.com's client bundle and stores them. A stored id wins over the one built into the binary.

The refresh also reads each operation's feature flags and adds the ones the binary does not know yet. This clears stale-features errors (code `336`), and a code `336` starts a refresh by itself.

The refresh needs at least one enabled account, because x.com serves its client bundle only to a logged-in browser.

## Settings

| Setting | Effect | Applies |
|---|---|---|
| Enable writes | Allows write endpoints. Off by default. | Immediately |
| Enable public fallback | See [Public fallback](./accounts#public-fallback). Off by default. | Immediately |
| Log retention | Days to keep request logs. `0` keeps them forever. | At the next hourly cleanup |
| Daily request cap per account | Reads per account per UTC day. `0` means no cap. | Immediately |
| Proxy URL | Sends every x.com request through this proxy. | After a restart |
| User-Agent override | Replaces the default User-Agent. Leave empty to match the TLS profile. | After a restart |
| TLS client profile | The browser fingerprint of x.com requests. Leave empty for the default. Move to a newer Chrome profile when x.com starts answering with Cloudflare `403` blocks. | After a restart |
| x-client-transaction-id override | Leave empty to generate the header at runtime. | After a restart |
