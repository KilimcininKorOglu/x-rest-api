# Kimlik doğrulama

Her `/v1` isteği `Authorization` header'ında bir API key ister:

```http
Authorization: Bearer <key>
```

Key'leri yönetim panelindeki **API Keys** sayfasında oluşturursunuz. Panel yeni key'i bir kez gösterir. Key'i daha sonra da görüntüleyebilirsiniz.

| Yanıt                                    | Neden                                           |
|------------------------------------------|-------------------------------------------------|
| `401` `missing Authorization Bearer key` | Header yok veya `Bearer <key>` biçiminde değil. |
| `401` `invalid or disabled API key`      | Key yok veya devre dışı.                        |

## Key seçenekleri

Her key'in iki seçeneği vardır:

- **Write.** Key yazma endpoint'lerini çağırabilir: gönderi paylaşma, beğenme, takip etme, silme ve benzerleri. Bu izni olmayan key `403` `this API key is not allowed to write` yanıtını alır.
- **Bound account.** Hesaba özel okumalar ve yazma işlemleri bu hesapla çalışır. Key başka bir hesabı kullanamaz: `X-Account` header'ında farklı bir hesap belirten istek `403` `this API key is bound to another account: leave out X-Account or name the bound account` yanıtını alır. Hesap belirtmeyen sıradan okumalar yine bütün hesaplar arasında rotasyona girer. Hesabı sildiğinizde panel, bu hesaba bağlı key'leri devre dışı bırakır. Böyle bir key'i yeniden etkinleştirirseniz key'in bağlı hesabı olmaz ve key her hesabı kullanabilir.

## Hesap seçimi

Her istek tek bir x.com hesabıyla çalışır. Sunucu hesabı şu sırayla seçer:

1. `X-Account` header'ı varsa, hesabı etiketiyle seçer. Etiket, hesabın `@` olmadan yazılmış x.com kullanıcı adıdır:

   ```bash
   curl -H "Authorization: Bearer $KEY" -H "X-Account: example_user" \
     http://localhost:8430/v1/me/home
   ```

   Kayıtlı hiçbir hesaba ait olmayan bir etiket `400` alır. Bu kural hesap kullanan bütün route'larda geçerlidir. Devre dışı bir hesap `403` `the account is disabled: check it in the admin panel and enable it` yanıtını alır. Hesabı bağlı bir key kullandığında da yanıt aynıdır.

2. Hesaba özel bir istekte key'in bağlı olduğu hesabı kullanır.
3. Sıradan bir okumada rotasyondaki sıradaki hesabı kullanır. Ayrıntılar için [Hesaplar ve rotasyon](./accounts) sayfasına bakın.

Hesaba özel okumalar, oturum açmış hesabın kendi verisini okur. Bunlar `/v1/me` altındaki her şeyi (ana sayfa timeline'ı, bookmark'lar, bildirimler, taslaklar, analitik ve `/v1/me` adresindeki profil), DM'leri, X Calls'u, bir tweet'in altındaki gizli yanıtları (`/v1/tweets/{tweetId}/hidden`) ve bir kullanıcının takipçilerinden hesabın takip ettiklerini (`/v1/users/{handle}/followers-you-know`) kapsar. Bütün yazma işlemleri de hesaba özeldir. `X-Account` header'ı veya bağlı bir key yoksa bu istekler şu yanıtı döndürür:

```json
{ "error": { "code": "account_required", "message": "this endpoint needs a specific account: send X-Account or bind the API key to an account" } }
```

## Yazma işlemleri

Bir yazma isteği yalnızca üç koşul birlikte sağlandığında çalışır:

1. Yönetim panelindeki Settings sayfasında **Enable writes** açık olmalıdır. Kapalıysa yanıt `403` `writes are disabled (enable them in the admin panel)` olur.
2. Key'in yazma izni olmalıdır.
3. İstek bir hesap belirtmelidir: `X-Account` header'ıyla veya bağlı bir key ile.

Yazma işlemleri rotasyona girmez. Çünkü bir yazma işlemi tek bir kimlik adına yapılır.
