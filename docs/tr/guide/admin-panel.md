# Yönetim paneli

Yönetim paneli `/admin` adresindedir ve API ile aynı portta çalışır. İlk ziyarette bir kurulum sayfası açılır ve admin hesabını oluşturur. Sayfa, sunucu logundaki kurulum kodunu ister. Ayrıntılar için [Güvenlik](./security#ilk-kurulum) sayfasına bakın. Sonraki her ziyarette bu hesabın kullanıcı adı ve şifresi sorulur. Panel arayüzü İngilizcedir. Bu sayfa paneldeki adları aynen kullanır.

Geniş ekranda sayfalar soldaki menüde listelenir. Telefonda sayfalar üstteki **Menu** düğmesinin altındadır. Tablolar da telefonda her satır için bir karta dönüşür.

## Rotation map

İlk sayfa hesap havuzunu bir metro hat haritası olarak çizer. Her hesap bir duraktır ve duraklar hesap id'sine göre sıralanır. **All operations** hattı bütün hesapları gösterir. Bu hattın altında, kilitli bir hesabı olan her işlem kendi hattını alır. Hattın rengi işlemin türünü gösterir: arama, kullanıcılar, zaman akışları, tweet'ler ve diğerleri.

Bir durağın şekli durumunu gösterir. Bu yüzden durum renk olmadan da okunur:

| Şekil             | Durum                                                                 |
|-------------------|-----------------------------------------------------------------------|
| Dolu nokta        | Hazır                                                                 |
| Halka             | O işlemde kilitli                                                     |
| Yarısı dolu nokta | Günlük istek sınırına ulaştı. Hesap UTC gece yarısına kadar dinlenir. |
| Üstü çizili halka | Devre dışı                                                            |

Kilitli bir durak hesabı, kalan süreyi ve kilidin açılacağı saati gösterir. Durağın çubuğu kalan süre kadar uzundur. Sayfadaki bütün çubuklar tek bir ölçek kullanır: en uzun kilidin süresi, 15 dakikanın katına yukarı yuvarlanır. Günlük sınırdaki ve devre dışı hesapların adı yalnızca **All operations** hattında yazar. Günlük sınırdaki veya devre dışı bir hesabın tuttuğu kilit hat çizmez. Çünkü rotasyon bu hesapları hiçbir işlem için kullanmaz.

Bir durağa tıklayınca **Accounts** sayfasında o hesabın satırı açılır.

Haritanın üstündeki özet şunları sayar: etkin hesaplar, bugün sınıra ulaşan hesaplar, kilitli işlemler ve son 24 saatteki başarısız istekler. Başarısız istek, sunucunun 5xx ile yanıtladığı veya x.com'un hata döndürdüğü istektir. 429 rate limit buna bir örnektir. Sunucunun x.com'a sormadan verdiği 4xx yanıtı, örneğin yanlış bir API key, çağıranın hatasıdır ve sayılmaz. Harita ve özet 30 saniyede bir yenilenir. Son yenilemenin saati özetin sonunda görünür. Durak şekillerinin açıklaması özet ile harita arasındadır. En son 10 istek aşağıda listelenir.

## Accounts

Bir hesabı `auth_token` ve `ct0` cookie'leriyle eklersiniz. Panel hesabın kullanıcı adını cookie'lerden okur ve hesabı bu adla kaydeder. `X-Account` header'ında kullanılan etiket bu addır. x.com, sunucudan gelen kullanıcı adı ve şifre ile girişi reddeder. Bu yüzden panelde şifre formu yoktur. Ekleme formu iki cookie'nin tarayıcıda nerede durduğunu gösterir: geliştirici araçlarında Application (Chrome, Edge) veya Storage (Firefox), ardından Cookies ve `https://x.com`.

Her satır şunları gösterir: hesabın durumu, x.com'un bildirdiği hata, **Locked operations** sütunu ve her kilidin kalan süresi, son kullanım zamanı.

**Test cookies** düğmesi hesaba özel bir okuma çalıştırır ve cookie'lerin ait olduğu kullanıcı adını gösterir. Böylece geçersiz bir cookie, gerçek bir istek ona ulaşmadan fark edilir. Gerçek bir kimlik doğrulama hatası hesabı devre dışı bırakır. Geçici bir hata veya rate limit hesabı etkin bırakır.

## API keys

Key oluşturur, etkinleştirir, devre dışı bırakır ve silersiniz. Yeni key oluşturulduktan sonra sayfanın üstünde gösterilir. Key tabloda da görünür kalır. Her key'e yazma izni verebilir ve key'i bir hesaba bağlayabilirsiniz. Ayrıntılar için [Kimlik doğrulama](./authentication) sayfasına bakın.

## Feeds

Kaydedilmiş her RSS feed'ini gösterir: türü (kullanıcı, liste veya arama), hedefi, her okumadaki tweet sayısı, sahibi olan key ve kaydedildiği tarih. **Delete** düğmesi onay aldıktan sonra feed'i siler. Bundan sonra feed'in adresi 404 döndürür. Sayfa feed'in adresini gösteremez, çünkü sunucu token'ın yalnızca hash'ini saklar. Ayrıntılar için [Feed'ler](./v1#feed-ler) bölümüne bakın.

## Request log

Geçerli bir API key taşıyan her `/v1` isteğini gösterir: method, path, durum kodu, x.com durum kodu, süre, hesap, key, istemci IP'si, istek numarası ve hata. İstek numarası, yanıttaki `X-Request-Id` değeridir. Geçerli key'i olmayan veya query string yüzünden reddedilen istek burada görünmez. Bu istekler yalnızca sunucunun standart çıktıya yazdığı erişim logunda yer alır. Kayıtları path'in bir parçasına veya istek numarasının tamamına göre filtreleyebilir ve sayfalar arasında gezinebilirsiniz. Arama terimleri gibi body alanları log'a yazılmaz. Bir feed okuması token ile değil, feed'in id'si ile `/feeds/` altında yazılır.

Sunucu logu standart çıktıya yazılır. Her olay `key=value` biçiminde tek bir satırdır ve `time`, `level` (`INFO`, `WARN` veya `ERROR`) ve `msg` alanlarını taşır. Bir istekle ilgili satırda `request_id` alanı da bulunur. Böylece hatalı bir yanıtın numarasıyla hatanın nedenini logda bulabilirsiniz:

```bash
docker compose logs api | grep request_id=0123456789abcdef
```

## Audit log

Panelde yapılan her değişikliği gösterir: zaman, admin, işlem, hedef, eski ve yeni değer, istemci IP'si. Hesap, API key, feed ve ayar değişiklikleri, cookie testleri, queryId yenilemeleri, şifre değişiklikleri ve kapatılan oturumlar kaydedilir. İlk kurulum, her giriş, başarısız giriş ve çıkış da kaydedilir. Başarısız girişte kullanıcı adı yalnızca admin'in adıysa yazılır, çünkü şifre bazen yanlış alana yazılır. Bekleme sırasında reddedilen deneme kaydedilmez. Şifre, cookie ve API key hiçbir zaman yazılmaz. Proxy adresi, kullanıcı adı ve şifresi olmadan gösterilir.

Değişiklik ve kaydı birlikte saklanır. Bu yüzden kaydedilemeyen bir değişiklik yapılmaz. Cookie testi ve queryId yenilemesi ise çalıştıktan sonra kaydedilir. Bu kayıt yazılamazsa panel bunu bildirir. Log en yeni 10.000 kaydı tutar. Bunların en fazla 1.000'i başarısız giriş olabilir. Ayrıca `reset-admin` komutu bu kayıtları silmez.

## Query IDs

x.com her GraphQL işlemini bir query id ile tanımlar. Bu id'ler x.com'un web sürümleriyle değişir. **Refresh from x.com** düğmesi güncel id'leri x.com'un istemci paketlerinden ve web istemcisinin gerektiğinde yüklediği her chunk'tan okur ve kaydeder. Listeler, yer işaretleri, topluluklar ve Grok bu chunk'lardadır. Kaydedilen id, binary'nin içindeki id'nin yerine geçer. Settings bölümündeki **Refresh query IDs automatically every hour** aynı yenilemeyi başlangıçta ve sonra her saat çalıştırır; varsayılan olarak kapalıdır.

Sunucu başladıktan sonraki ilk yenileme bütün chunk'ları indirir. Bu yaklaşık 32 MB'tır. Sunucu her chunk'tan okuduğunu bellekte tutar. Bu yüzden sonraki yenilemeler yalnızca x.com'un sonradan eklediği chunk'ları indirir. Bir chunk iki kez indirilemezse yenileme durur ve hiçbir id kaydedilmez.

Yenileme `call.x.com` üzerindeki X Calls uygulamasını ve `chat.x.com` üzerindeki XChat uygulamasını da okur, çünkü takvim ve XChat işlemleri web istemcisinin hiçbir chunk'ında yoktur. Bu uygulamalardan biri okunamazsa yenileme bunu log'a yazar ve diğer id'leri korur.

Yenileme her işlemin feature flag'lerini de okur ve binary'nin henüz bilmediği flag'leri ekler. Böylece her istek, web istemcisinin gönderdiği flag'leri taşır. x.com, bir flag'i eksik olan isteğe `336` kodlu eski feature flag hatasıyla değil, veriyle cevap verir. Bir `336` hatası yenilemeyi kendiliğinden başlatır.

Yenileme için hesap gerekmez. Yenileme, istemci paketlerinin listesini `x.com/i/jf/` sayfasından okur. x.com bu sayfayı oturum açmadan sunar. Bu sayfada paket listesi yoksa yenileme `x.com/home` sayfasını ilk etkin hesabın cookie'leriyle yükler. Çünkü x.com bu sayfadaki paket listesini yalnızca oturum açmış bir tarayıcıya sunar.

## Settings

Ayarların altındaki **Admin password** bölümü şifreyi değiştirir. **Sign out other sessions** düğmesi diğer bütün tarayıcıların oturumunu kapatır. Ayrıntılar için [Güvenlik](./security#admin-sifresini-degistirme) sayfasına bakın.

| Ayar                                       | Etkisi                                                                                                                                                                                                                                                                                                                                                                                                         | Ne zaman uygulanır        |
|--------------------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|---------------------------|
| Allow write requests                       | Yazma endpoint'lerine izin verir. Varsayılan olarak kapalıdır.                                                                                                                                                                                                                                                                                                                                                 | Hemen                     |
| Allow the public no-account fallback       | Ayrıntılar için [Public fallback](./accounts#public-fallback) bölümüne bakın. Varsayılan olarak kapalıdır.                                                                                                                                                                                                                                                                                                     | Hemen                     |
| Allow new search feeds                     | `POST /v1/feeds` ile search feed kaydetmeyi açar. Varsayılan olarak kapalıdır, çünkü x.com `SearchTimeline`'ı otomatik yoklamaya karşı izler; kayıtlı search feed'leri çalışmaya devam eder.                                                                                                                                                                                                                   | Hemen                     |
| Refresh query IDs automatically every hour | queryId yenilemesini başlangıçta ve sonra her saat çalıştırır. Varsayılan olarak kapalıdır; ilk yenileme x.com'un istemci chunk'larını indirir.                                                                                                                                                                                                                                                                | Sonraki saatlik kontrolde |
| Log retention in days                      | İstek kayıtlarının tutulacağı gün sayısı. `0` kayıtları hiç silmez.                                                                                                                                                                                                                                                                                                                                            | Saatlik temizlikte        |
| Daily request cap per account              | Hesap başına UTC günündeki okuma sayısı. `0` sınır olmadığı anlamına gelir. Ayrıntılar için [Günlük sınır](./accounts#gunluk-sınır) bölümüne bakın.                                                                                                                                                                                                                                                            | Hemen                     |
| Daily backups to keep                      | Diskte tutulacak günlük veritabanı kopyası sayısı. Varsayılan 7'dir; `0` yedek almaz. Ayrıntılar için [Yedekleme ve geri yükleme](./backup) sayfasına bakın.                                                                                                                                                                                                                                                   | Saatlik kontrolde         |
| Proxy URL                                  | x.com'a giden her isteği bu proxy üzerinden gönderir.                                                                                                                                                                                                                                                                                                                                                          | Yeniden başlatmadan sonra |
| User-Agent override                        | Varsayılan User-Agent yerine geçer. TLS profiliyle eşleşmesi için boş bırakın. `sec-ch-ua` header'ları bu değerdeki Chrome sürümünü ve işletim sistemini izler. Başka bir tarayıcının User-Agent değeri (Firefox, Edge, Opera) `sec-ch-ua` header'ı göndermez.                                                                                                                                                 | Yeniden başlatmadan sonra |
| TLS client profile                         | x.com isteklerinin tarayıcı parmak izi. Yalnızca `chrome_` profilleri kabul edilir, çünkü User-Agent ve `sec-ch-ua` header'ları Chrome'u bildirir. Varsayılan için boş bırakın. Varsayılan profil TLS oturumlarını Chrome gibi yeniden kullanır. Adında `_PSK` olmayan bir profil oturumları hiç yeniden kullanmaz. x.com Cloudflare `403` engelleri döndürmeye başlarsa daha yeni bir Chrome profiline geçin. | Yeniden başlatmadan sonra |
| x-client-transaction-id override           | Header'ın çalışma anında üretilmesi için boş bırakın.                                                                                                                                                                                                                                                                                                                                                          | Yeniden başlatmadan sonra |
