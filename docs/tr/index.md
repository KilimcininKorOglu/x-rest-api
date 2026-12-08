---
layout: home

hero:
  name: x-rest-api
  text: x.com için REST API
  tagline: /v1 REST API'si. Çoklu hesap rotasyonu ve yönetim paneliyle gelir. Tek binary, tek port.
  image:
    src: /favicon.svg
    alt: x-rest-api
  actions:
    - theme: brand
      text: Başlarken
      link: /tr/guide/getting-started
    - theme: alt
      text: /v1 API referansı
      link: /tr/reference/v1

features:
  - title: Yerel /v1 API
    details: Profiller, timeline'lar, arama, listeler, topluluklar, Space'ler, DM'ler ve yazma işlemleri düz JSON olarak gelir. Cursor ile sayfalama, CSV ve RSS çıktısı desteklenir.
    link: /tr/guide/v1
    linkText: /v1 kullanımı
  - title: Çoklu hesap rotasyonu
    details: Okuma istekleri hesaplar arasında sırayla dağılır. Bekleme süresi işlem bazındadır. Aramada limite takılan bir hesap timeline isteklerine yanıt vermeye devam eder.
    link: /tr/guide/accounts
    linkText: Hesaplar ve rotasyon
  - title: Yönetim paneli
    details: Hesapları, API key'leri, query id'leri, ayarları ve istek kayıtlarını tarayıcıdan yönetirsiniz. Panel API ile aynı portta çalışır.
    link: /tr/guide/admin-panel
    linkText: Yönetim paneli
---
