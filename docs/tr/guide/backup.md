# Yedekleme ve geri yükleme

Bütün veriler tek bir SQLite dosyasında durur: hesap cookie'leri, API key'ler, admin kullanıcısı, ayarlar, kayıtlı feed'ler ve loglar. Bu dosya kaybolursa bütün hesapları yeniden eklemeniz gerekir ve bütün feed adresleri değişir.

::: warning
Yedek de veritabanı gibi düz metin cookie ve API key içerir. Yedeği bir parola gibi saklayın.
:::

## Günlük yedekler

Sunucu veritabanını günde bir kez, yanındaki `backups` dizinine kopyalar. Örnek ad: `data/backups/x-rest-api-20260101-100000.db`. Addaki saat UTC'dir. Sunucu en yeni 7 kopyayı tutar ve daha eskilerini siler. Adı farklı olan dosyalar hiçbir zaman silinmez.

Sayıyı Settings sayfasındaki **Daily backups to keep** alanından değiştirin. `0` günlük yedekleri kapatır. Yedek alınamazsa hata sunucu loguna yazılır ve eski kopyalar yerinde kalır.

Bu kopyalar veritabanıyla aynı diskte durur. Veritabanı bozulursa veya bir kayıt yanlışlıkla silinirse işe yararlar. Disk kaybolursa işe yaramazlar. Bu yüzden dizini başka bir makineye de kopyalayın. Örneğin o makinede her gün çalışan bir cron görevi kullanın:

```bash
rsync -a server:/path/to/x-rest-api/data/backups/ ./x-rest-api-backups/
```

## Hemen yedek alma

Komut, sunucu çalışırken de kullanılabilir. Var olan bir dosyanın üzerine yazmaz.

Docker ile:

```bash
docker compose exec api /app/x-rest-api backup /app/data/backups/manual.db
```

Binary ile, sunucunun kullandığı `DB_PATH` değeriyle:

```bash
./bin/x-rest-api backup data/backups/manual.db
```

## Yedeği geri yükleme

Önce sunucuyu durdurun. Veritabanı bir sunucuda açıkken komut çalışmayı reddeder.

Docker ile:

```bash
docker compose stop api
docker compose run --rm api restore /app/data/backups/x-rest-api-20260101-100000.db
docker compose up -d api
```

Binary ile:

```bash
./bin/x-rest-api restore data/backups/x-rest-api-20260101-100000.db
```

Komut hiçbir şeyi değiştirmeden önce yedeği denetler. Bozuk bir dosyayı veya x-rest-api'ye ait olmayan bir veritabanını reddeder. Mevcut veritabanının adını `x-rest-api.db.before-restore-` ve saat olarak değiştirir ve bu adı yazdırır. Bu dosyaya ihtiyacınız kalmayınca onu silin.

Yedeği veritabanının üzerine kopyalayarak geri yüklemeyin. SQLite eski `x-rest-api.db-wal` dosyasını geri yüklenen veritabanına uygular ve veritabanı bozulur.

## Kaybedebileceğiniz veriler

Günlük yedekler açıksa geri yükleme en fazla yaklaşık bir günlük değişikliği kaybettirir. Geri yüklemeden sonra dört şeyi kontrol edin:

- **Accounts** sayfasındaki hesaplar hâlâ çalışıyor mu? **Test cookies** düğmesini kullanın, çünkü x.com yedekten sonra bir oturumu kapatmış olabilir.
- Yedekten sonra sildiğiniz API key'ler geri gelir. Onları yeniden silin.
- Yedekten sonra Settings sayfasında yaptığınız değişiklikler kaybolur.
- Admin şifresi, yedekteki şifreye döner. Şifreyi sızdığı için sonradan değiştirdiyseniz yeniden değiştirin.
