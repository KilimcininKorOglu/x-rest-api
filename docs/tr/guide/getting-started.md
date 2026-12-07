# Başlarken

x-rest-api tek bir Go binary'sidir. Yerel API `/v1` altında, X API v2 uyumlu katman `/2` altında, yönetim paneli de `/admin` altında çalışır. Üçü de aynı portu kullanır. Veriler tek bir SQLite dosyasında tutulur.

## Docker ile çalıştırma

```bash
git clone https://github.com/KilimcininKorOglu/x-rest-api.git
cd x-rest-api
docker compose up -d --build api
```

Servis `127.0.0.1:8430` adresinde dinler. SQLite veritabanı `./data` dizininden bağlanır. Bu yüzden `docker compose down` sonrasında da korunur.

Port yalnızca `127.0.0.1` üzerinde yayımlanır. Bunun iki nedeni var: servis TLS sonlandırmaz ve veritabanı cookie'leri ve API key'leri düz metin olarak tutar. Servisi dışarı açmak için önüne TLS kullanan bir reverse proxy koyun. Ayrıntılar için [Güvenlik](./security) sayfasına bakın.

## Binary ile çalıştırma

Build için Go ve `make` gerekir:

```bash
make build
PORT=8430 ./bin/x-rest-api
```

## İlk adımlar

1. `http://localhost:8430/admin` adresini açın. İlk ziyarette bir kurulum sihirbazı açılır ve admin hesabını oluşturur.
2. Bir veya daha fazla x.com hesabı ekleyin. `auth_token` ve `ct0` cookie'lerini tarayıcınızın geliştirici araçlarından kopyalayın (Application, Cookies, `x.com`).
3. Bir API key oluşturun. Gerekirse key'e yazma izni verin veya key'i bir hesaba bağlayın. Ayrıntılar için [Kimlik doğrulama](./authentication) sayfasına bakın.
4. API'yi çağırın:

```bash
curl -H "Authorization: Bearer $KEY" \
  http://localhost:8430/v1/users/example_user
```

## Environment değişkenleri

Ortamdan yalnızca iki ayar okunur. Diğer bütün ayarlar SQLite içinde durur ve yönetim panelinden değiştirilir.

| Değişken | Varsayılan | Görevi |
|---|---|---|
| `PORT` | `8430` | Dinlenen port. Sunucu `0.0.0.0` adresine bağlanır. |
| `DB_PATH` | `data/x-rest-api.db` | SQLite dosyası. Düz metin cookie ve key tutar. `0600` izniyle oluşturulur. |

## Açık endpoint'ler

Bu path'ler API key istemez:

| Path | İçerik |
|---|---|
| `/health` | Sunucunun çalıştığını gösteren kontrol |
| `/openapi.json` | `/v1` için OpenAPI belgesi. Route tablosundan üretilir. |
| `/openapi-v2.json` | `/2` için OpenAPI belgesi |
| `/docs` | `/openapi.json` üzerinde Swagger UI. Binary'nin içinden sunulur. |
