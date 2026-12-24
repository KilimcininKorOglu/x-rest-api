# Authentication

Every `/v1` request needs an API key in the `Authorization` header:

```http
Authorization: Bearer <key>
```

Create keys in the admin panel under **API Keys**. The panel shows a new key once and lets you view it later.

| Response                                 | Cause                                                       |
|------------------------------------------|-------------------------------------------------------------|
| `401` `missing Authorization Bearer key` | The header is missing or is not in the form `Bearer <key>`. |
| `401` `invalid or disabled API key`      | The key does not exist or is disabled.                      |

## Key options

Each key has two options:

- **Write.** The key may call write endpoints (post, like, follow, delete and so on). A key without it gets `403` `this API key is not allowed to write`.
- **Bound account.** Account-scoped reads and writes use this account. The key cannot use another one: a request that names a different account in `X-Account` gets `403` `this API key is bound to another account: leave out X-Account or name the bound account`. Ordinary reads that name no account still rotate over all accounts. When you delete the account, the panel disables the keys bound to it. If you enable such a key again, it has no bound account and can name any account.

## Choosing the account

A request runs as one x.com account. The server picks it in this order:

1. The `X-Account` header names an account by its label, the x.com handle without `@`:

   ```bash
   curl -H "Authorization: Bearer $KEY" -H "X-Account: example_user" \
     http://localhost:8430/v1/me/home
   ```

   A label that no stored account has gets `400`, on every route that uses an account. A disabled account gets `403` `the account is disabled: check it in the admin panel and enable it`, also when a bound key uses it.

2. For an account-scoped request, the key's bound account.
3. For an ordinary read, the next account in the rotation. See [Accounts and rotation](./accounts).

Account-scoped reads act on the logged-in account's own data: everything under `/v1/me` (home timeline, bookmarks, notifications, drafts, analytics and the profile at `/v1/me`), DMs, X Calls, the hidden replies under a tweet (`/v1/tweets/{tweetId}/hidden`) and the followers of a user that the account follows (`/v1/users/{handle}/followers-you-know`). Every write is account-scoped too. Without `X-Account` or a bound key, these return:

```json
{ "error": { "code": "account_required", "message": "this endpoint needs a specific account: send X-Account or bind the API key to an account" } }
```

## Writes

A write succeeds only when all three conditions hold:

1. **Enable writes** is on in the admin panel Settings. Otherwise the response is `403` `writes are disabled (enable them in the admin panel)`.
2. The key has write permission.
3. The request names an account, with `X-Account` or a bound key.

Writes never rotate, because a write acts as one identity.
