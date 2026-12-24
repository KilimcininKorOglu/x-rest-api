# Accounts and rotation

x-rest-api calls x.com with the cookies of the accounts you add in the admin panel. With several accounts, reads spread across them.

## Rotation

A read that does not name an account goes to the next enabled account, round-robin. x.com rate-limits each GraphQL operation separately, so the server locks an account per operation, not as a whole:

| Event                                         | Lock on that operation     |
|-----------------------------------------------|----------------------------|
| x.com answers `429`                           | 15 minutes                 |
| x.com answers `404`                           | 5 minutes                  |
| `x-rate-limit-remaining` falls to the reserve | Until `x-rate-limit-reset` |

The reserve is the part of each limit that rotation leaves to the account's owner. **Rate-limit reserve** in Settings sets it as a percentage of the limit: 10 by default, and `0` uses the whole limit.

A locked account is skipped for that operation only. An account cooling down on search still serves timelines. The **Accounts** page shows each account's active locks.

A read that names a user by handle first asks x.com for the user's id, which is an operation of its own (`UserByScreenName`). Such a read skips an account that is locked on either of the two operations. A read that names the user by numeric id does not need the first one, so it still works while every account is locked on it.

When no account is available, the response is `503`. Its `Retry-After` header gives the seconds until the first account comes free.

## Daily cap

**Daily request cap per account** in Settings limits how many reads the server sends through one account per UTC day. `0`, the default, means no cap.

- Every read counts when it is sent, also one that x.com answers with an error or with nothing. A read that moves to another account counts on each account it tried. Writes are not counted and not refused.
- Rotation skips an account at the cap.
- A read that names the account, with `X-Account` or through a bound key, gets `429` with the code `daily_limit`. `Retry-After` gives the seconds until midnight UTC, and nothing is sent to x.com.

x.com's own limits help you choose a number. x.com allows one account 50 reads of a user's timeline per 15 minutes, and other operations have limits of their own. It also has a 24-hour limit per account. x.com does not publish that number, and no header shows it. Start low, for example with a few hundred reads, and raise the cap while x.com sends no code `88`.

## Automatic disabling

When x.com reports bad or expired cookies, the server disables the account and shows the reason in the panel. This covers error codes `32` and `326`, and a `403` with the body `OK`. Replace the cookies and enable the account again. Until then a request that names the account, with `X-Account` or through a bound key, gets `403` and nothing is sent to x.com. **Test cookies** in the panel still works.

Error code `326` with a `bounce_location` of `https://twitter.com/account/access` means x.com locked the account and wants a browser check. Clear that check in a browser before you use the account again.

A rate limit (code `88`) never disables an account, even while its 15-minute budget is not used up. x.com also has a 24-hour limit that no header shows. The account rests on that operation for 15 minutes, and the next account takes the request.

A stale-features error (code `336`) starts a query id refresh. See [Admin panel](./admin-panel#query-ids).

## Public fallback

The public fallback is off by default. Turn it on in Settings (**enable public fallback**). When every account is exhausted, or an authenticated read gets `401` or `403`, three endpoints fall back to credential-free sources:

- `GET /v1/users/{handle}` (non-numeric handle)
- `GET /v1/tweets/{tweetId}`
- `GET /v1/tweets/{tweetId}/single`

The sources are tried in this order:

| Order | Source                                      | Serves                    |
|-------|---------------------------------------------|---------------------------|
| 1     | x.com's own embed endpoint (syndication)    | A single tweet            |
| 2     | Guest GraphQL with a guest token from x.com | A single tweet, a profile |
| 3     | FxTwitter                                   | A single tweet, a profile |

The first two stay on x.com's own hosts. FxTwitter is last because it is the only source that sends the query to a third party.

The embed endpoint is skipped when its reply cannot stand for the requested tweet. For a retweet id it returns the original tweet, so the guest source answers instead and returns the retweet. For a long tweet the embed endpoint cuts the text, so the guest source answers with the full text. A quote tweet also goes to the guest source, because the embed endpoint cuts a long quoted text without saying so.

`/v1/tweets/{tweetId}` returns `{tweet, replies: []}` from the fallback, because no credential-free source serves a reply thread. Timelines and search have no fallback: x.com serves neither to a logged-out client.

`/v1/users/{handle}/tweets/syndication` is a separate route, not a fallback. It reads the embedded profile timeline that x.com serves with no account. That page is a selection x.com picks, not the newest posts: none of the account's newest posts were on the pages read, and the order is not by date. It has one page and no cursor. It cuts a long post at about 280 characters with no mark. x.com allows 30 reads per 15 minutes from one IP. After x.com refuses, or after the last read of a window, the route answers 429 with `Retry-After` until x.com's reset time. In that time the server does not ask x.com.

`POST /v1/tweets/{tweetId}/oembed` is also a separate route that uses no account. Its options travel in the JSON body, and an empty body takes x.com's defaults. It returns x.com's oEmbed reply: `html` holds the embed blockquote, `width` is 550 unless `maxwidth` is set, and `height` is always null. For a repost id x.com embeds the original post. x.com silently drops an option value it does not take (for example `Dark` as the theme) and moves a `maxwidth` outside 220 to 550 into that range. So the route checks every option and answers 400 for a bad value without asking x.com. `theme` is `light` or `dark`. `align` is `left`, `right`, `center` or `none`. `maxwidth` is a whole number from 220 to 550. The four flags are JSON booleans. `hide_thread` hides the parent post only when the tweet is a reply.
