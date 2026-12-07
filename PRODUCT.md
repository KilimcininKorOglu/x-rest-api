# Product

<!-- impeccable:product-schema 1 -->

## Platform

web

## Users

A small team that runs one self-hosted x-rest-api instance and shares its admin panel. They use it from mixed devices: desktop browsers at a desk and phones away from it. API consumers (scripts and services calling `/v1` and `/2` with a Bearer key) never see the panel; they see the documentation site.

## Product Purpose

x-rest-api is a single Go binary that exposes x.com's private GraphQL and REST 1.1 surface as a REST API: a native `/v1` API and an X API v2 compatible `/2` layer, on one port. The admin panel at `/admin` is where the team keeps that service working: it holds the x.com accounts whose cookies the API rotates through, the API keys callers use, the request log, the GraphQL query ids, and the runtime settings. Success means the team sees at a glance whether the service can serve requests, and fixes what stops it (an expired cookie, a locked account, a stale query id) without leaving the panel.

## Positioning

The panel is the control room of a multi-account rotation pool. Its distinct facts are per-operation account locks (an account cooling down on search still serves timelines), automatic disabling of accounts whose cookies fail, a live query-id refresh from x.com's client bundle, and a full log of every `/v1` and `/2` request with the upstream status beside the local one.

## Operating Context

- Accounts, API keys, request logs, query ids and settings are used with about equal frequency; no single page dominates.
- Pages: setup (first visit only), sign-in, Rotation map, Accounts, API keys, Request log, Query IDs, Settings.
- Server-rendered Go `html/template` pages with htmx for partial swaps (the log table and its pager, and the rotation map's 30-second refresh). Templates, CSS and htmx are embedded in the binary with `go:embed`; the panel loads no third-party resources.
- The panel shares the API's port and is reached over plain HTTP on localhost or behind a TLS reverse proxy.

## Capabilities and Constraints

- Accounts: add by `auth_token` and `ct0` cookies (the label is the x.com handle the cookies report), test, enable, disable, delete; status, error message, per-operation locks with unlock time, last use.
- API keys: create with a name, optional write permission and optional bound account; the new key is shown once and stays viewable; enable, disable, delete.
- Logs: filter by path, page size, numbered pagination; columns are time, method, path, status, upstream status, latency, account, key, client IP, error.
- Query IDs: refresh from x.com; table of overrides in effect.
- Settings: enable writes, enable public fallback, log retention days, daily request cap per account, proxy URL, User-Agent override, TLS client profile, x-client-transaction-id override. Transport settings apply after a restart; the rest apply at once.
- The panel UI is English.
- Destructive actions (delete account, delete key) ask for confirmation.
- Every page must keep working without JavaScript except the htmx log filter and pager and the map refresh. (Inferred from the server-rendered design; not stated by the team.)
- Secrets in view: API keys are shown in full, cookies are entered but never displayed.

## Brand Commitments

None binding. The logo is two transit lines crossing into an X at an interchange ring, on the ink of the panel's side rail; it is also the favicon of the panel and the documentation site.

## Evidence on Hand

- Logo/favicon: `internal/server/static/favicon.svg` (copied to `docs/public/favicon.svg`).
- Real data exists only on a running instance. Screenshots and examples use synthetic handles (`example_user`) and ids; never real accounts, keys, cookies or IP addresses.

## Product Principles

1. Health first: whether the service can serve requests right now is visible without hunting.
2. Every failure names its cause and the fix the team can take in the panel.
3. Dense data stays readable on a phone; nothing important is cut off or needs horizontal scrolling to understand.
4. Secrets are handled deliberately: shown only where the task needs them, never echoed back.
5. The panel stays self-contained: one binary, no external assets, no build step for the UI.

## Accessibility & Inclusion

No product-specific standard was set. Work to WCAG 2.2 AA: keyboard reachability, visible focus, sufficient contrast, labels on every control. (Inferred as a sensible default; not stated by the team.)
