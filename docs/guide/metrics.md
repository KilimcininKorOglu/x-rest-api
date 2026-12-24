# Metrics

`GET /metrics` reports the state of the server in the Prometheus text format. It needs a Bearer API key, like `/v1`. Any enabled key can read it, a key bound to an account included. Create a separate key without write permission for your monitoring system.

```bash
curl -H "Authorization: Bearer YOUR_API_KEY" http://127.0.0.1:8430/metrics
```

A scrape writes no row to the request log. When the server cannot read its accounts from the database, the answer is 500 with no metrics.

## Prometheus

Save the API key in a file that only Prometheus can read, and name that file in the scrape configuration:

```yaml
scrape_configs:
  - job_name: x-rest-api
    scrape_interval: 30s
    authorization:
      type: Bearer
      credentials_file: /etc/prometheus/x-rest-api.key
    static_configs:
      - targets: ["127.0.0.1:8430"]
```

## Series

| Metric                                     | Type      | Labels                      | Meaning                                                     |
|--------------------------------------------|-----------|-----------------------------|-------------------------------------------------------------|
| `x_rest_api_http_requests_total`           | counter   | `route`, `method`, `status` | Answered requests                                           |
| `x_rest_api_http_request_duration_seconds` | histogram | `route`, `method`           | Time to answer a request                                    |
| `x_rest_api_upstream_errors_total`         | counter   | `operation`, `status`       | Requests that x.com refused or did not answer               |
| `x_rest_api_accounts`                      | gauge     | `state`                     | Accounts that are `ready`, `disabled` or at the `daily_cap` |
| `x_rest_api_account_locks`                 | gauge     | `operation`                 | Ready accounts that rest on an operation                    |
| `x_rest_api_queryid_refreshes_total`       | counter   | `result`                    | Finished queryId refreshes, `success` or `failure`          |
| `x_rest_api_request_log_failures_total`    | counter   |                             | Request log rows that the server could not write            |
| `go_goroutines`                            | gauge     |                             | Goroutines that exist now                                   |
| `go_memstats_heap_alloc_bytes`             | gauge     |                             | Memory of the allocated heap objects                        |
| `go_memstats_sys_bytes`                    | gauge     |                             | Memory that the server got from the operating system        |
| `process_start_time_seconds`               | gauge     |                             | Start time of the server, in Unix seconds                   |

Counters start at 0 when the server starts.

- `route` is the pattern of the route, such as `/v1/users/{handle}`, never the requested path. A request that is refused before its route is known, for example one without a key, has the route `/v1/*`. A path that no route has is `unmatched`.
- `method` is `other` when no route can have the method.
- `status` of a request is `499` when the client closed the connection before the read was done. The server then stops the read at x.com.
- `status` of an x.com error is the HTTP status that x.com sent. It is `none` when x.com did not answer, and `200` when x.com reported the error in a successful reply. One read can try up to three accounts, so one request can add several x.com errors and still succeed. Requests of the public fallback are not counted.
- The ready accounts minus the locks of an operation are the accounts that can serve this operation now.

No label holds an account name, a handle, an id, an API key or a feed token.

## Suggested alerts

```yaml
groups:
  - name: x-rest-api
    rules:
      - alert: XRestApiNoReadyAccount
        expr: x_rest_api_accounts{state="ready"} == 0
        for: 5m
        annotations:
          summary: No account can serve reads
      - alert: XRestApiOperationExhausted
        expr: x_rest_api_account_locks >= on (instance, job) group_left () x_rest_api_accounts{state="ready"}
        for: 15m
        annotations:
          summary: Every ready account rests on {{ $labels.operation }}
      - alert: XRestApiServerErrors
        expr: sum(rate(x_rest_api_http_requests_total{status=~"5.."}[10m])) / sum(rate(x_rest_api_http_requests_total[10m])) > 0.1
        for: 10m
        annotations:
          summary: More than 10% of the requests end in a 5xx
      - alert: XRestApiQueryIdRefreshFailed
        expr: increase(x_rest_api_queryid_refreshes_total{result="failure"}[3h]) > 1
        annotations:
          summary: The queryId refresh failed more than once in 3 hours
      - alert: XRestApiRequestLogFailed
        expr: increase(x_rest_api_request_log_failures_total[15m]) > 0
        annotations:
          summary: The server cannot write its request log
```

The first alert also fires on a server that has no account yet.
