import { defineConfig, type DefaultTheme } from 'vitepress'

// DOCS_BASE is the public base path. The Pages workflow sets it from
// actions/configure-pages: "/" on a custom domain, "/<repo>/" on the project
// page. It must start and end with a slash.
const base = process.env.DOCS_BASE ?? '/'
if (!base.startsWith('/') || !base.endsWith('/')) {
  throw new Error(`DOCS_BASE must start and end with "/", got ${JSON.stringify(base)}`)
}

const repo = 'https://github.com/KilimcininKorOglu/x-rest-api'

function enSidebar(): DefaultTheme.Sidebar {
  return [
    {
      text: 'Guide',
      items: [
        { text: 'Getting started', link: '/guide/getting-started' },
        { text: 'Authentication', link: '/guide/authentication' },
        { text: 'Accounts and rotation', link: '/guide/accounts' },
        { text: 'Using /v1', link: '/guide/v1' },
        { text: 'Admin panel', link: '/guide/admin-panel' },
        { text: 'Backup and restore', link: '/guide/backup' },
        { text: 'Metrics', link: '/guide/metrics' },
        { text: 'Security', link: '/guide/security' }
      ]
    },
    {
      text: 'Reference',
      items: [
        { text: '/v1 API reference', link: '/reference/v1' }
      ]
    },
    { text: 'Release notes', link: '/changelog' }
  ]
}

function trSidebar(): DefaultTheme.Sidebar {
  return [
    {
      text: 'Rehber',
      items: [
        { text: 'Başlarken', link: '/tr/guide/getting-started' },
        { text: 'Kimlik doğrulama', link: '/tr/guide/authentication' },
        { text: 'Hesaplar ve rotasyon', link: '/tr/guide/accounts' },
        { text: '/v1 kullanımı', link: '/tr/guide/v1' },
        { text: 'Yönetim paneli', link: '/tr/guide/admin-panel' },
        { text: 'Yedekleme ve geri yükleme', link: '/tr/guide/backup' },
        { text: 'Metrikler', link: '/tr/guide/metrics' },
        { text: 'Güvenlik', link: '/tr/guide/security' }
      ]
    },
    {
      text: 'Referans',
      items: [
        { text: '/v1 API referansı', link: '/tr/reference/v1' }
      ]
    },
    { text: 'Sürüm notları', link: '/tr/changelog' }
  ]
}

export default defineConfig({
  base,
  title: 'x-rest-api',
  cleanUrls: true,
  lastUpdated: false,
  head: [['link', { rel: 'icon', type: 'image/svg+xml', href: `${base}favicon.svg` }]],

  themeConfig: {
    logo: '/favicon.svg',
    socialLinks: [{ icon: 'github', link: repo }],
    search: {
      provider: 'local',
      options: {
        locales: {
          tr: {
            translations: {
              button: { buttonText: 'Ara', buttonAriaLabel: 'Ara' },
              modal: {
                displayDetails: 'Ayrıntılı listeyi göster',
                resetButtonTitle: 'Aramayı sıfırla',
                backButtonTitle: 'Aramayı kapat',
                noResultsText: 'Sonuç bulunamadı',
                footer: {
                  selectText: 'Seç',
                  selectKeyAriaLabel: 'enter',
                  navigateText: 'Gezin',
                  navigateUpKeyAriaLabel: 'yukarı ok',
                  navigateDownKeyAriaLabel: 'aşağı ok',
                  closeText: 'Kapat',
                  closeKeyAriaLabel: 'esc'
                }
              }
            }
          }
        }
      }
    }
  },

  locales: {
    root: {
      label: 'English',
      lang: 'en',
      description: 'A REST API over x.com, with an admin panel.',
      themeConfig: {
        nav: [
          { text: 'Guide', link: '/guide/getting-started', activeMatch: '/guide/' },
          { text: 'Reference', link: '/reference/v1', activeMatch: '/reference/' },
          { text: 'Release notes', link: '/changelog' }
        ],
        sidebar: enSidebar()
      }
    },
    tr: {
      label: 'Türkçe',
      lang: 'tr',
      link: '/tr/',
      description: "x.com için REST API, yönetim paneliyle birlikte.",
      themeConfig: {
        nav: [
          { text: 'Rehber', link: '/tr/guide/getting-started', activeMatch: '/tr/guide/' },
          { text: 'Referans', link: '/tr/reference/v1', activeMatch: '/tr/reference/' },
          { text: 'Sürüm notları', link: '/tr/changelog' }
        ],
        sidebar: trSidebar(),
        outline: { label: 'Bu sayfada' },
        docFooter: { prev: 'Önceki sayfa', next: 'Sonraki sayfa' },
        darkModeSwitchLabel: 'Görünüm',
        lightModeSwitchTitle: 'Açık temaya geç',
        darkModeSwitchTitle: 'Koyu temaya geç',
        sidebarMenuLabel: 'Menü',
        returnToTopLabel: 'Başa dön',
        langMenuLabel: 'Dili değiştir',
        notFound: {
          title: 'SAYFA BULUNAMADI',
          quote: 'Aradığınız sayfa bu adreste yok.',
          linkLabel: 'Ana sayfaya git',
          linkText: 'Ana sayfaya dön'
        }
      }
    }
  }
})
