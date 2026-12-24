# Hesaplar ve rotasyon

x-rest-api, x.com'u yönetim panelinde eklediğiniz hesapların cookie'leriyle çağırır. Birden fazla hesap varsa okuma istekleri bu hesaplar arasında dağılır.

## Rotasyon

Hesap belirtmeyen bir okuma, sıradaki etkin hesaba gider (round-robin). x.com her GraphQL işlemini ayrı ayrı sınırlar. Bu yüzden sunucu bir hesabı tamamen değil, yalnızca o işlem için kilitler:

| Olay                                       | O işlemdeki kilit süresi            |
|--------------------------------------------|-------------------------------------|
| x.com `429` döndürür                       | 15 dakika                           |
| x.com `404` döndürür                       | 5 dakika                            |
| `x-rate-limit-remaining` ayrılan paya iner | `x-rate-limit-reset` zamanına kadar |

Ayrılan pay, rotasyonun her limitten hesabın sahibine bıraktığı bölümdür. Settings'teki **Rate-limit reserve** bu payı limitin yüzdesi olarak belirler. Varsayılan değer 10'dur, `0` limitin tamamını kullanır.

Kilitli hesap yalnızca o işlemde atlanır. Aramada beklemeye alınan bir hesap timeline isteklerine yanıt vermeye devam eder. **Accounts** sayfası her hesabın etkin kilitlerini gösterir.

Kullanıcıyı handle ile belirten bir okuma, önce x.com'dan kullanıcının id'sini ister. Bu, ayrı bir işlemdir (`UserByScreenName`). Böyle bir okuma, iki işlemden birinde kilitli olan hesabı atlar. Kullanıcıyı sayısal id ile belirten okuma ilk işleme ihtiyaç duymaz. Bu yüzden bütün hesaplar o işlemde kilitliyken de çalışır.

Kullanılabilir hesap kalmadığında yanıt `503` olur. `Retry-After` header'ı ilk hesabın kaç saniye sonra boşalacağını gösterir.

## Günlük sınır

Settings sayfasındaki **Daily request cap per account** ayarı, sunucunun bir hesapla UTC gününde göndereceği okuma sayısını sınırlar. Varsayılan değer `0`'dır ve sınır olmadığı anlamına gelir.

- Her okuma gönderildiği anda sayılır. x.com'un hata veya boş yanıt verdiği okuma da sayılır. Başka hesaba geçen bir okuma, denediği her hesapta sayılır. Yazma işlemleri sayılmaz ve engellenmez.
- Rotasyon, sınıra ulaşan hesabı atlar.
- Hesabı `X-Account` ile veya bağlı bir key ile belirten okuma `429` ve `daily_limit` kodunu alır. `Retry-After` header'ı UTC gece yarısına kaç saniye kaldığını gösterir ve x.com'a hiçbir şey gönderilmez.

Sayıyı seçerken x.com'un kendi limitlerine bakın. x.com, bir hesaba kullanıcı timeline'ı için 15 dakikada 50 okuma izni verir. Diğer işlemlerin ayrı limitleri vardır. x.com'un hesap başına 24 saatlik bir limiti de vardır. x.com bu sayıyı açıklamaz ve hiçbir header onu göstermez. Düşük bir sayıyla başlayın, örneğin birkaç yüz okuma. x.com `88` kodunu göndermiyorsa sınırı artırın.

## Otomatik devre dışı bırakma

x.com cookie'lerin hatalı veya süresi dolmuş olduğunu bildirdiğinde sunucu hesabı devre dışı bırakır. Neden panelde görünür. Bu durum `32` ve `326` hata kodlarını ve gövdesi `OK` olan bir `403` yanıtını kapsar. Cookie'leri yenileyin ve hesabı tekrar etkinleştirin. O zamana kadar bu hesabı `X-Account` ile veya bağlı bir key ile kullanan istek `403` alır ve x.com'a hiçbir şey gönderilmez. Paneldeki **Test cookies** düğmesi çalışmaya devam eder.

`bounce_location` değeri `https://twitter.com/account/access` olan bir `326` hatası, x.com'un hesabı kilitlediğini ve tarayıcıda bir doğrulama istediğini gösterir. Hesabı tekrar kullanmadan önce bu doğrulamayı tarayıcıda tamamlayın.

Limit hatası (`88` kodu) hesabı hiçbir zaman devre dışı bırakmaz. Hesabın 15 dakikalık limiti dolmamış olsa da bu kural geçerlidir, çünkü x.com'un hiçbir header'da görünmeyen 24 saatlik bir limiti de vardır. Hesap o işlemde 15 dakika dinlenir ve isteği sıradaki hesap yanıtlar.

Eski feature flag'leri bildiren `336` hatası bir query id yenilemesini başlatır. Ayrıntılar için [Yönetim paneli](./admin-panel#query-ids) sayfasına bakın.

## Public fallback

Public fallback varsayılan olarak kapalıdır. Settings sayfasından (**enable public fallback**) açabilirsiniz. Bütün hesaplar tükendiğinde veya kimlik doğrulamalı bir okuma `401` ya da `403` aldığında, üç endpoint kimlik bilgisi gerektirmeyen kaynaklara geçer:

- `GET /v1/users/{handle}` (sayısal olmayan handle)
- `GET /v1/tweets/{tweetId}`
- `GET /v1/tweets/{tweetId}/single`

Kaynaklar şu sırayla denenir:

| Sıra | Kaynak                                         | Sunduğu veri              |
|------|------------------------------------------------|---------------------------|
| 1    | x.com'un kendi embed endpoint'i (syndication)  | Tek bir tweet             |
| 2    | x.com'dan alınan guest token ile guest GraphQL | Tek bir tweet, bir profil |
| 3    | FxTwitter                                      | Tek bir tweet, bir profil |

İlk iki kaynak x.com'un kendi sunucularında kalır. FxTwitter sonda yer alır, çünkü sorguyu üçüncü bir tarafa gönderen tek kaynak odur.

Embed endpoint'inin cevabı istenen tweeti karşılamıyorsa bu kaynak atlanır. Bir retweet id'si için endpoint asıl tweeti döndürür. Bu durumda cevabı guest kaynağı verir ve retweet'i döndürür. Uzun bir tweette endpoint metni keser. Bu durumda cevabı guest kaynağı tam metinle verir. Alıntı içeren bir tweetin cevabını da guest kaynağı verir, çünkü endpoint uzun bir alıntı metnini bunu belirtmeden keser.

Fallback ile `/v1/tweets/{tweetId}` yanıtı `{tweet, replies: []}` olur. Çünkü kimlik bilgisi gerektirmeyen hiçbir kaynak yanıt zincirini sunmaz. Timeline'lar ve aramanın fallback'i yoktur: x.com bunları oturum açmamış bir istemciye sunmaz.

`/v1/users/{handle}/tweets/syndication` ayrı bir route'tur, fallback değildir. x.com'un hesap olmadan sunduğu gömülü profil timeline'ını okur. Bu sayfa x.com'un seçtiği gönderilerdir, en yeni gönderiler değildir: okunan sayfalarda hesabın en yeni gönderilerinden hiçbiri yoktu ve sıra tarihe göre değildi. Sayfa tektir ve cursor yoktur. Uzun bir gönderi yaklaşık 280 karakterde işaretsiz kesilir. x.com bir IP'den 15 dakikada 30 okumaya izin verir. x.com isteği reddettiğinde veya bir dönemin son okuması yapıldığında route, x.com'un reset zamanına kadar `Retry-After` ile 429 döner. Bu sürede sunucu x.com'a istek göndermez.

`POST /v1/tweets/{tweetId}/oembed` da hesap kullanmayan ayrı bir route'tur. Seçenekleri JSON body'de gider. Boş bir body x.com'un varsayılan değerlerini kullanır. x.com'un oEmbed yanıtını döndürür: `html` alanı embed blockquote'unu taşır, `maxwidth` verilmezse `width` 550 olur ve `height` her zaman null gelir. Bir repost id'si için x.com asıl gönderiyi gömer. x.com almadığı bir seçenek değerini (örneğin tema olarak `Dark`) haber vermeden yok sayar. 220 ile 550 aralığının dışındaki bir `maxwidth` değerini de bu aralığa çeker. Bu yüzden route her seçeneği kontrol eder ve hatalı bir değere x.com'a sormadan 400 döner. `theme` değeri `light` veya `dark` olur. `align` değeri `left`, `right`, `center` veya `none` olur. `maxwidth` 220 ile 550 arasında bir tam sayıdır. Dört flag JSON boolean değeri alır. `hide_thread` üst gönderiyi yalnızca tweet bir yanıtsa gizler.
