# Security

## Stored secrets

The SQLite database stores account cookies and API keys as plaintext. This is by design: the server must send the cookies to x.com. Keep the database file and its volume private. The server creates the file with mode `0600`.

Never commit the database, a `.env` file or a cookie file to a repository.

## Network exposure

The admin panel and the API share one port, and the server terminates no TLS. The Docker Compose file publishes the port on `127.0.0.1` only. To reach the service from another machine, put it behind a reverse proxy with TLS and restrict who can connect.

The server sends no CORS headers, so a web page on another origin cannot call it from a browser.

## First-run setup

A server without an admin shows its setup page to everyone who can reach it. The page therefore asks for a setup code. The server writes the code to its log at startup, and only someone who can read that log can create the admin. The code works for one setup, and a restart creates a new one. A server that already has an admin writes no code.

## Admin panel sessions

- Signing in sets the `admin_session` cookie for 12 hours. It is `HttpOnly` and `SameSite=Lax`, and it is `Secure` when the request arrives over TLS or through a proxy that sends `X-Forwarded-Proto: https`.
- Every form the panel posts carries a token tied to the session, and the server refuses a POST whose token is missing or wrong with `403`. The setup and sign-in forms come before a session, so they use a token from the `SameSite=Strict` cookie `admin_csrf` instead.
- Sign out is a POST from the Sign out button. A plain link to the sign-out address does not end the session.
- Panel pages are sent with `Cache-Control: no-store`, so no browser or proxy cache keeps them.

## Wrong passwords

The server limits password guesses per client address. The fifth wrong password in a row starts a wait of 30 seconds, and each further one doubles it, up to 15 minutes. During a wait the server answers `429` with `Retry-After` and checks no password, the right one included. The sign-in form and the **Admin password** form share the count.

The right password clears the count, and so do 15 quiet minutes after a wait or a restart of the server. Sessions that are already open keep working.

An IPv6 client is counted by its `/64` network. The server does not read `X-Forwarded-For`, because any client can write that header. Behind a reverse proxy all clients share the proxy's address, so an attack through the proxy can make you wait up to 15 minutes as well. To prevent that, restrict who can reach `/admin` in the proxy.

## Change the admin password

Open **Settings** and fill in **Admin password**. The form asks for the current password. A password has at most 72 bytes.

The change ends every session. The browser that made the change gets a new session and stays signed in, so a stolen session cookie stops working too. To end the other sessions and keep the password, use **Sign out other sessions** on the same page.

## Reset a lost admin password

The `reset-admin` command removes the admin and ends its sessions. Accounts, API keys, feeds and settings stay, and the API keeps working. The server can run while you use the command.

With Docker:

```bash
docker compose exec api /app/x-rest-api reset-admin
```

With the binary, using the same `DB_PATH` as the server:

```bash
./bin/x-rest-api reset-admin
```

Then open `/admin/setup` and create the admin again. When the page opens, the server writes a new setup code to its log, see [First-run setup](#first-run-setup).

## Responsible use

- Use the API only with your own accounts or with accounts you are authorized to use.
- Keep request volumes modest and use the daily request cap.
- Datacenter IP addresses are the strongest signal x.com uses to flag accounts. Run the server from a residential connection, or set a residential proxy in Settings.
