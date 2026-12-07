# Security

## Stored secrets

The SQLite database stores account cookies and API keys as plaintext. This is by design: the server must send the cookies to x.com. Keep the database file and its volume private. The server creates the file with mode `0600`.

Never commit the database, a `.env` file or a cookie file to a repository.

## Network exposure

The admin panel and the API share one port, and the server terminates no TLS. The Docker Compose file publishes the port on `127.0.0.1` only. To reach the service from another machine, put it behind a reverse proxy with TLS and restrict who can connect.

The server sends no CORS headers, so a web page on another origin cannot call it from a browser.

## Responsible use

- Use the API only with your own accounts or with accounts you are authorized to use.
- Keep request volumes modest and use the daily request cap.
- Datacenter IP addresses are the strongest signal x.com uses to flag accounts. Run the server from a residential connection, or set a residential proxy in Settings.
