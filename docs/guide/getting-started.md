# Getting started

x-rest-api is a single Go binary. It serves the API at `/v1` and the admin panel at `/admin`, both on one port. It stores its data in one SQLite file.

## Run with Docker

```bash
git clone https://github.com/KilimcininKorOglu/x-rest-api.git
cd x-rest-api
docker compose up -d --build api
```

The service listens on `127.0.0.1:8430`. The SQLite database is bind-mounted from `./data`, so it survives `docker compose down`.

::: warning
On Docker Desktop, do not open the database from the host (for example with `sqlite3`) while the container runs. SQLite file locks do not cross the bind mount, so the two sides can write at the same time and lose data. Stop the container first, or open a copy of `x-rest-api.db` and `x-rest-api.db-wal`.
:::

The port is published on `127.0.0.1` only, because the service terminates no TLS and the database holds plaintext cookies and API keys. Put a TLS reverse proxy in front of it to expose it. See [Security](./security).

## Run the binary

The build needs Go and `make`:

```bash
make build
PORT=8430 ./bin/x-rest-api
```

## First steps

1. Open `http://localhost:8430/admin`. The first visit shows a setup wizard that creates the admin account. It asks for the setup code that the server wrote to its log at startup. With Docker, read it with `docker compose logs api`.
2. Add one or more x.com accounts. Copy the `auth_token` and `ct0` cookies from your browser's developer tools (Application, Cookies, `x.com`).
3. Create an API key. Give it write permission or bind it to an account if you need them. See [Authentication](./authentication).
4. Call the API:

```bash
curl -H "Authorization: Bearer $KEY" \
  http://localhost:8430/v1/users/example_user
```

## Environment

Only two settings come from the environment. Every other setting lives in SQLite and is managed in the admin panel.

| Variable  | Default              | Purpose                                                                           |
|-----------|----------------------|-----------------------------------------------------------------------------------|
| `PORT`    | `8430`               | Listen port. The server binds `0.0.0.0`.                                          |
| `DB_PATH` | `data/x-rest-api.db` | SQLite file. It holds plaintext cookies and keys and is created with mode `0600`. |

## Open endpoints

These paths need no API key:

| Path            | Content                                                                                         |
|-----------------|-------------------------------------------------------------------------------------------------|
| `/health`       | Liveness check: the process runs                                                                |
| `/ready`        | Readiness check: 503 when the database does not answer. Use it for a monitor or a load balancer |
| `/openapi.json` | OpenAPI document for `/v1`, generated from the route table                                      |
| `/docs`         | Swagger UI over `/openapi.json`, served from the binary                                         |
