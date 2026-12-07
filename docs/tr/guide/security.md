# Güvenlik

## Saklanan gizli bilgiler

SQLite veritabanı hesap cookie'lerini ve API key'leri düz metin olarak saklar. Bu bilinçli bir tasarımdır: sunucu cookie'leri x.com'a göndermek zorundadır. Veritabanı dosyasını ve volume'ünü gizli tutun. Sunucu dosyayı `0600` izniyle oluşturur.

Veritabanını, bir `.env` dosyasını veya bir cookie dosyasını hiçbir zaman bir repository'ye commit etmeyin.

## Ağa açılma

Yönetim paneli ve API aynı portu kullanır ve sunucu TLS sonlandırmaz. Docker Compose dosyası portu yalnızca `127.0.0.1` üzerinde yayımlar. Servise başka bir makineden erişmek için onu TLS kullanan bir reverse proxy arkasına koyun ve kimlerin bağlanabileceğini sınırlayın.

Sunucu CORS header'ı göndermez. Bu yüzden başka bir origin'deki web sayfası sunucuyu tarayıcıdan çağıramaz.

## Sorumlu kullanım

- API'yi yalnızca kendi hesaplarınızla veya kullanma yetkiniz olan hesaplarla kullanın.
- İstek sayılarını düşük tutun ve günlük sınırı kullanın.
- Veri merkezi IP adresleri, x.com'un hesapları işaretlemek için kullandığı en güçlü sinyaldir. Sunucuyu ev bağlantısından çalıştırın veya Settings sayfasında bir residential proxy ayarlayın.
