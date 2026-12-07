# Yönetim paneli

Yönetim paneli `/admin` adresindedir ve API ile aynı portta çalışır. İlk ziyarette bir kurulum sihirbazı açılır ve admin hesabını oluşturur. Sonraki her ziyarette bu hesabın kullanıcı adı ve şifresi sorulur. Panel arayüzü İngilizcedir. Bu sayfa paneldeki adları aynen kullanır.

## Dashboard

Hesap, key ve istek sayılarını ve son istekleri gösterir.

## Accounts

Bir hesabı `auth_token` ve `ct0` cookie'leriyle eklersiniz. Panel hesabın kullanıcı adını cookie'lerden okur ve hesabı bu adla kaydeder. `X-Account` header'ında kullanılan etiket bu addır.

Tabloda her hesabın durumu, son kullanım zamanı ve **Locked ops** sütunu görünür. Bu sütun, hesabın beklemede olduğu işlemleri listeler.

**Test** düğmesi hesaba özel bir okuma çalıştırır ve cookie'lerin ait olduğu kullanıcı adını gösterir. Böylece geçersiz bir cookie, gerçek bir istek ona ulaşmadan fark edilir. Gerçek bir kimlik doğrulama hatası hesabı devre dışı bırakır. Geçici bir hata veya rate limit hesabı etkin bırakır.

## API Keys

Key oluşturur, etkinleştirir, devre dışı bırakır ve silersiniz. Yeni key bir kez gösterilir ve daha sonra da görüntülenebilir. Her key'e yazma izni verebilir ve key'i bir hesaba bağlayabilirsiniz. Ayrıntılar için [Kimlik doğrulama](./authentication) sayfasına bakın.

## Logs

Her `/v1` ve `/2` isteğini gösterir: method, path, durum kodu, x.com durum kodu, süre, hesap, key, istemci IP'si ve hata. Kayıtları path'e göre filtreleyebilir ve sayfalar arasında gezinebilirsiniz.

## Query IDs

x.com her GraphQL işlemini bir query id ile tanımlar. Bu id'ler x.com'un web sürümleriyle değişir. **Refresh** düğmesi güncel id'leri x.com'un istemci paketinden okur ve kaydeder. Kaydedilen id, binary'nin içindeki id'nin yerine geçer.

Yenileme her işlemin feature flag'lerini de okur ve binary'nin henüz bilmediği flag'leri ekler. Bu, `336` kodlu eski feature flag hatalarını giderir. Bir `336` hatası yenilemeyi kendiliğinden de başlatır.

Yenileme için en az bir etkin hesap gerekir. Çünkü x.com istemci paketini yalnızca oturum açmış bir tarayıcıya sunar.

## Settings

| Ayar | Etkisi | Ne zaman uygulanır |
|---|---|---|
| Enable writes | Yazma endpoint'lerine izin verir. Varsayılan olarak kapalıdır. | Hemen |
| Enable public fallback | Ayrıntılar için [Public fallback](./accounts#public-fallback) bölümüne bakın. Varsayılan olarak kapalıdır. | Hemen |
| Log retention | İstek kayıtlarının tutulacağı gün sayısı. `0` kayıtları hiç silmez. | Saatlik temizlikte |
| Daily request cap per account | Hesap başına UTC günündeki okuma sayısı. `0` sınır olmadığı anlamına gelir. | Hemen |
| Proxy URL | x.com'a giden her isteği bu proxy üzerinden gönderir. | Yeniden başlatmadan sonra |
| User-Agent override | Varsayılan User-Agent yerine geçer. TLS profiliyle eşleşmesi için boş bırakın. | Yeniden başlatmadan sonra |
| TLS client profile | x.com isteklerinin tarayıcı parmak izi. Varsayılan için boş bırakın. x.com Cloudflare `403` engelleri döndürmeye başlarsa daha yeni bir Chrome profiline geçin. | Yeniden başlatmadan sonra |
| x-client-transaction-id override | Header'ın çalışma anında üretilmesi için boş bırakın. | Yeniden başlatmadan sonra |
