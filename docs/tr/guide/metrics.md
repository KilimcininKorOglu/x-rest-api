# Metrikler

`GET /metrics`, sunucunun durumunu Prometheus metin biçiminde verir. `/v1` gibi Bearer API key ister. Açık olan her key bu adresi okuyabilir, bir hesaba bağlı key'ler de buna dahildir. İzleme sisteminiz için yazma izni olmayan ayrı bir key oluşturun.

```bash
curl -H "Authorization: Bearer YOUR_API_KEY" http://127.0.0.1:8430/metrics
```

Bu istekler istek loguna satır yazmaz. Sunucu hesapları veritabanından okuyamazsa yanıt 500 olur ve metrik içermez.

## Prometheus

API key'i yalnızca Prometheus'un okuyabildiği bir dosyaya kaydedin. Ardından dosyanın yolunu ayara yazın:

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

## Seriler

| Metrik                                     | Tür       | Label'lar                   | Anlamı                                                                               |
|--------------------------------------------|-----------|-----------------------------|--------------------------------------------------------------------------------------|
| `x_rest_api_http_requests_total`           | counter   | `route`, `method`, `status` | Yanıtlanan istekler                                                                  |
| `x_rest_api_http_request_duration_seconds` | histogram | `route`, `method`           | Bir isteğin yanıtlanma süresi                                                        |
| `x_rest_api_upstream_errors_total`         | counter   | `operation`, `status`       | x.com'un reddettiği veya yanıtlamadığı istekler                                      |
| `x_rest_api_accounts`                      | gauge     | `state`                     | Hazır (`ready`), kapalı (`disabled`) ve günlük sınıra ulaşmış (`daily_cap`) hesaplar |
| `x_rest_api_account_locks`                 | gauge     | `operation`                 | Bir işlemde dinlenen hazır hesaplar                                                  |
| `x_rest_api_queryid_refreshes_total`       | counter   | `result`                    | Biten queryId yenilemeleri: başarılı (`success`) veya başarısız (`failure`)          |
| `x_rest_api_request_log_failures_total`    | counter   |                             | Sunucunun yazamadığı istek logu satırları                                            |
| `go_goroutines`                            | gauge     |                             | O andaki goroutine sayısı                                                            |
| `go_memstats_heap_alloc_bytes`             | gauge     |                             | Heap'te ayrılmış nesnelerin kapladığı bellek                                         |
| `go_memstats_sys_bytes`                    | gauge     |                             | Sunucunun işletim sisteminden aldığı bellek                                          |
| `process_start_time_seconds`               | gauge     |                             | Sunucunun başlama zamanı (Unix saniyesi)                                             |

Counter'lar sunucu başladığında 0'dan başlar.

- `route`, istenen path değil route şablonudur. Örnek: `/v1/users/{handle}`. Route'u belli olmadan reddedilen istek (örneğin key'i olmayan istek) `/v1/*` olarak görünür. Hiçbir route'a uymayan path `unmatched` olur.
- `method`, hiçbir route'un kullanmadığı bir method için `other` olur.
- İstemci okuma bitmeden bağlantıyı kapatırsa isteğin `status` değeri `499` olur. Sunucu bu durumda x.com'daki okumayı durdurur.
- x.com hatasındaki `status`, x.com'un gönderdiği HTTP durum kodudur. x.com yanıt vermediyse `none` olur. x.com hatayı başarılı bir yanıtın içinde bildirdiyse `200` olur. Bir okuma en fazla üç hesabı dener. Bu yüzden tek istek birkaç x.com hatası ekleyip yine de başarılı olabilir. Public fallback istekleri sayılmaz.
- Hazır hesap sayısından bir işlemin kilit sayısını çıkarın. Sonuç, o işlemi o anda yapabilen hesap sayısıdır.

Hiçbir label hesap adı, kullanıcı adı, id, API key veya feed token'ı içermez.

## Önerilen alarmlar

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

İlk alarm, henüz hesap eklenmemiş bir sunucuda da çalar.
