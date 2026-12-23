# Güvenlik

## Saklanan gizli bilgiler

SQLite veritabanı hesap cookie'lerini ve API key'leri düz metin olarak saklar. Bu bilinçli bir tasarımdır: sunucu cookie'leri x.com'a göndermek zorundadır. Veritabanı dosyasını ve volume'ünü gizli tutun. Sunucu dosyayı `0600` izniyle oluşturur.

Veritabanını, bir `.env` dosyasını veya bir cookie dosyasını hiçbir zaman bir repository'ye commit etmeyin.

## Ağa açılma

Yönetim paneli ve API aynı portu kullanır ve sunucu TLS sonlandırmaz. Docker Compose dosyası portu yalnızca `127.0.0.1` üzerinde yayımlar. Servise başka bir makineden erişmek için onu TLS kullanan bir reverse proxy arkasına koyun ve kimlerin bağlanabileceğini sınırlayın.

Sunucu CORS header'ı göndermez. Bu yüzden başka bir origin'deki web sayfası sunucuyu tarayıcıdan çağıramaz.

## İlk kurulum

Admin hesabı olmayan bir sunucu, kurulum sayfasını ona erişebilen herkese gösterir. Bu yüzden sayfa bir kurulum kodu ister. Sunucu kodu açılışta loguna yazar. Admin hesabını yalnızca bu logu okuyabilen kişi oluşturabilir. Kod tek bir kurulum için geçerlidir ve sunucu yeniden başlayınca yeni bir kod üretilir. Admin hesabı olan sunucu loga kod yazmaz.

## Yönetim paneli oturumları

- Oturum açınca `admin_session` cookie'si 12 saatliğine ayarlanır. Cookie `HttpOnly` ve `SameSite=Lax` flag'lerini taşır. İstek TLS üzerinden veya `X-Forwarded-Proto: https` gönderen bir proxy üzerinden gelirse cookie `Secure` olur.
- Panelin gönderdiği her form, oturuma bağlı bir token taşır. Token'ı eksik veya yanlış olan bir POST `403` ile reddedilir. Kurulum ve oturum açma formları oturumdan önce gelir. Bu yüzden bu iki form token'ı `SameSite=Strict` flag'li `admin_csrf` cookie'sinden alır.
- Çıkış, Sign out düğmesinin gönderdiği bir POST isteğidir. Çıkış adresine verilen düz bir bağlantı oturumu kapatmaz.
- Panel sayfaları `Cache-Control: no-store` ile gönderilir. Bu yüzden hiçbir tarayıcı veya proxy cache'i bu sayfaları saklamaz.

## Sorumlu kullanım

- API'yi yalnızca kendi hesaplarınızla veya kullanma yetkiniz olan hesaplarla kullanın.
- İstek sayılarını düşük tutun ve günlük sınırı kullanın.
- Veri merkezi IP adresleri, x.com'un hesapları işaretlemek için kullandığı en güçlü sinyaldir. Sunucuyu ev bağlantısından çalıştırın veya Settings sayfasında bir residential proxy ayarlayın.
