---
layout: home

hero:
  name: x-rest-api
  text: A REST API over x.com
  tagline: A native /v1 API and an X API v2 compatible /2 layer, with multi-account rotation and an admin panel. One binary, one port.
  image:
    src: /favicon.svg
    alt: x-rest-api
  actions:
    - theme: brand
      text: Get started
      link: /guide/getting-started
    - theme: alt
      text: /v1 API reference
      link: /reference/v1
    - theme: alt
      text: /2 API reference
      link: /reference/v2

features:
  - title: Native /v1 API
    details: Profiles, timelines, search, lists, communities, Spaces, DMs and writes as flat JSON, with cursor paging, CSV and RSS output.
    link: /guide/v1
    linkText: Using /v1
  - title: X API v2 compatible /2
    details: The official paths, field selection and envelope. An existing v2 client needs only a new base URL.
    link: /guide/v2
    linkText: Using /2
  - title: Multi-account rotation
    details: Reads rotate across accounts with per-operation cooldowns, so an account limited on search still serves timelines.
    link: /guide/accounts
    linkText: Accounts and rotation
  - title: Admin panel
    details: Manage accounts, API keys, query ids, settings and the request log from the browser, on the same port.
    link: /guide/admin-panel
    linkText: Admin panel
---
