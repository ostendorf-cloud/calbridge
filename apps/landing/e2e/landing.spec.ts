// SPDX-License-Identifier: Elastic-2.0

import colors from '@calbridge/theme/colors.json' with { type: 'json' }
import AxeBuilder from '@axe-core/playwright'
import { expect, test as base, type Page, type Route } from '@playwright/test'

// The addresses the test server writes in place of the placeholders: e2e/static-server.ts.
const docs = 'https://docs.calbridge.de'
const imprint = 'https://example.com/imprint'
const privacy = 'https://example.com/privacy'
const emptyLegalSite = `http://127.0.0.1:${process.env.E2E_LANDING_BARE_PORT}`
const repository = 'https://github.com/ostendorf-cloud/calbridge'

// Every test fails on a console error, a page error or a request to another origin.
const test = base.extend({
  page: async ({ page, baseURL }, use) => {
    const problems: string[] = []
    page.on('console', (message) => {
      if (message.type() !== 'error') return
      // The page of an unknown address: the browser logs the status 404, and Nuxt logs the error it shows.
      if (page.url().endsWith('/no-such-page')) return
      problems.push(message.text())
    })
    page.on('pageerror', (error) => problems.push(error.message))
    page.on('request', (request) => {
      const url = request.url()
      if (
        !url.startsWith('data:') &&
        !url.startsWith('blob:') &&
        new URL(url).origin !== new URL(baseURL!).origin
      )
        problems.push(`request to another origin: ${url}`)
    })
    await use(page)
    expect(problems).toEqual([])
  },
})

const pages = [
  { locale: 'en-US', heading: 'Copy events from one calendar into another, across providers' },
  {
    locale: 'de-DE',
    heading: 'Termine von einem Kalender in einen anderen kopieren, auch zwischen Anbietern',
  },
]

for (const { locale, heading } of pages) {
  test.describe(locale, () => {
    test('renders one h1, the landmarks and the sections', async ({ page }) => {
      await page.goto(`/${locale}`)
      await expect(page.locator('html')).toHaveAttribute('lang', locale)
      await expect(page.getByRole('heading', { level: 1 })).toHaveCount(1)
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(heading)
      await expect(page.getByRole('banner')).toBeVisible()
      await expect(page.getByRole('main')).toBeVisible()
      await expect(page.getByRole('contentinfo')).toBeVisible()
      // The features, how it works, the source and license, and the closing call to action.
      await expect(page.getByRole('heading', { level: 2 })).toHaveCount(4)
      await expect(
        page.getByRole('listitem').filter({ has: page.getByRole('heading', { level: 3 }) }),
      ).not.toHaveCount(0)
    })

    test('has the head of a page that search engines read', async ({ page }) => {
      await page.goto(`/${locale}`)
      await expect(page).toHaveTitle(/Calbridge/)
      await expect(page.locator('meta[property="og:site_name"]')).toHaveAttribute('content', 'Calbridge')
      await expect(page.locator('title')).toHaveCount(1)
      await expect(page.locator('meta[name="description"]')).toHaveAttribute('content', /.{40,}/)
      await expect(page.locator('link[rel="canonical"]')).toHaveAttribute(
        'href',
        `https://calbridge.de/${locale}`,
      )
      await expect(page.locator('link[rel="alternate"][hreflang]')).toHaveCount(3)
      await expect(page.locator('meta[property="og:image"]')).toHaveAttribute(
        'content',
        `https://calbridge.de/og/og-${locale}.png`,
      )
      await expect(page.locator('meta[property="og:image:width"]')).toHaveAttribute('content', '1200')
      await expect(page.locator('meta[property="og:image:height"]')).toHaveAttribute('content', '630')
      await expect(page.locator('meta[name="twitter:card"]')).toHaveAttribute(
        'content',
        'summary_large_image',
      )
      // The structured data names the site and the software.
      const data = JSON.parse((await page.locator('script[type="application/ld+json"]').textContent()) ?? '')
      expect(data['@graph'].map((item: { '@type': string | string[] }) => item['@type'])).toEqual([
        'WebSite',
        ['SoftwareApplication', 'SoftwareSourceCode'],
      ])
      expect(data['@graph'][1]).toMatchObject({ license: `${repository}/blob/main/LICENSE` })
      // The picture is a file of the site.
      const picture = await page.request.get(`/og/og-${locale}.png`)
      expect(picture.status()).toBe(200)
      expect(picture.headers()['content-type']).toBe('image/png')
      // The text is in the HTML of the build, not made by a script.
      const html = await (await page.request.get(`/${locale}`)).text()
      expect(html).toContain(heading)
    })

    test('links to the settings, not to a fixed address', async ({ page }) => {
      await page.goto(`/${locale}`)
      const prefix = locale === 'en-US' ? '' : `/${locale}`
      await expect(
        page.getByRole('banner').getByRole('link', { name: /Documentation|Dokumentation/ }),
      ).toHaveAttribute('href', `${docs}${prefix}`)
      await expect(
        page
          .getByRole('main')
          .getByRole('link', { name: /Documentation|Dokumentation/ })
          .first(),
      ).toHaveAttribute('href', `${docs}${prefix}`)
      await expect(page.getByRole('banner').getByRole('link', { name: /GitHub/ })).toHaveAttribute(
        'href',
        repository,
      )
      await expect(
        page
          .getByRole('main')
          .getByRole('link', { name: /^Repository/ })
          .first(),
      ).toHaveAttribute('href', repository)
      await expect(
        page.getByRole('main').getByRole('link', { name: /Elastic|Lizenz lesen|Read the license/ }),
      ).toHaveAttribute('href', `${repository}/blob/main/LICENSE`)
      await expect(
        page.getByRole('main').getByRole('link', { name: /What Calbridge stores|Was Calbridge speichert/ }),
      ).toHaveAttribute('href', `${docs}${prefix}/concepts/stored-data`)
    })

    test('says the service is in development and access will be by invitation, with no date, no price and no form', async ({
      page,
    }) => {
      await page.goto(`/${locale}`)
      await expect(
        page
          .getByText(
            /In development.*Access will be by invitation|in Entwicklung.*Zugang bekommst du später auf Einladung/,
          )
          .first(),
      ).toBeVisible()
      await expect(page.locator('form, input')).toHaveCount(0)
    })

    test('links the imprint and the privacy page from the footer, as the settings say', async ({ page }) => {
      await page.goto(`/${locale}`)
      const legal = page.getByRole('contentinfo').getByRole('navigation', { name: /Legal|Rechtliches/ })
      const build = legal.getByText('dev', { exact: true })
      await expect(build).toBeVisible()
      await expect(build.locator('..').locator('.sr-only')).toHaveText(
        locale === 'de-DE' ? 'Entwicklungsstand dev' : 'Development build dev',
      )
      await expect(legal.locator('a[href*="/releases/tag/"]')).toHaveCount(0)
      await expect(legal.getByRole('link', { name: /Imprint|Impressum/ })).toHaveAttribute('href', imprint)
      await expect(legal.getByRole('link', { name: /Privacy|Datenschutz/ })).toHaveAttribute('href', privacy)
    })

    // The file server removes the marked elements from the HTML of an image whose setting is empty
    // and writes the setting into the page. The test server does the first part, so this test reads
    // the HTML it serves, with no script that could put the links back.
    test('shows no legal link when the settings are empty', async ({ browser }) => {
      const context = await browser.newContext({ javaScriptEnabled: false })
      const page = await context.newPage()
      await page.goto(`${emptyLegalSite}/${locale}`)
      await expect(page.getByRole('contentinfo')).toBeVisible()
      const legal = page.getByRole('contentinfo').getByRole('navigation', { name: /Legal|Rechtliches/ })
      await expect(legal.getByRole('link')).toHaveCount(0)
      await expect(legal.getByText('dev', { exact: true })).toBeVisible()
      await expect(page.locator(`a[href="${imprint}"], a[href="${privacy}"]`)).toHaveCount(0)
      await expect(page.getByRole('contentinfo').getByRole('link', { name: /Repository/ })).toHaveAttribute(
        'href',
        repository,
      )
      await context.close()
    })

    for (const scheme of ['light', 'dark'] as const) {
      test(`has no accessibility finding in ${scheme} at desktop and phone width`, async ({ page }) => {
        await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' })
        for (const width of [1440, 360]) {
          await page.setViewportSize({ width, height: 900 })
          await page.goto(`/${locale}`)
          await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
          const result = await new AxeBuilder({ page }).analyze()
          expect(
            result.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.target.join(' ')).join(', ')}`),
          ).toEqual([])
        }
      })
    }

    const alt = (
      {
        'en-US':
          'The connections view of Calbridge with example accounts: calendars of three accounts and the connections between them',
        'de-DE':
          'Die Verbindungsansicht von Calbridge mit Beispieldaten: Kalender aus drei Konten und die Verbindungen zwischen ihnen',
      } as Record<string, string>
    )[locale]!

    for (const scheme of ['light', 'dark'] as const) {
      for (const [width, height] of [
        [1440, 900],
        [360, 780],
      ] as const) {
        test(`shows one hero sentence and screenshot in ${scheme} at ${width} pixels`, async ({ page }) => {
          await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' })
          await page.setViewportSize({ width, height })
          await page.goto(`/${locale}`)
          const lead = page.locator('.hero h1 + p')
          await expect(lead).toBeVisible()
          const sentences = new Intl.Segmenter(locale, { granularity: 'sentence' })
          expect([...sentences.segment((await lead.innerText()).trim())]).toHaveLength(1)
          const image = page.locator('img')
          await expect(image).toHaveCount(2)
          const shown = image.locator('visible=true')
          await expect(shown).toHaveCount(1)
          await expect(shown).toHaveJSProperty('complete', true)
          expect(await shown.evaluate((img: HTMLImageElement) => img.naturalWidth)).toBeGreaterThan(0)
          await expect(shown).toHaveAttribute('alt', alt)
          const source = await shown.evaluate((img: HTMLImageElement) => img.currentSrc)
          expect(source.endsWith(`/screens/hero-${locale}-${scheme}-${width}.webp`)).toBe(true)
        })
      }
    }

    test('the hero screenshot reserves its box before it loads', async ({ page }) => {
      await page.setViewportSize({ width: 1440, height: 900 })
      await page.emulateMedia({ colorScheme: 'light' })
      const held: Route[] = []
      await page.route('**/screens/*', (route) => {
        held.push(route)
        return Promise.resolve()
      })
      await page.goto(`/${locale}`, { waitUntil: 'domcontentloaded' })
      const shown = page.locator('img').locator('visible=true')
      await expect(shown).toHaveCount(1)
      const before = await shown.boundingBox()
      expect(before!.height).toBeGreaterThan(0)
      await expect.poll(() => held.length).toBeGreaterThan(0)
      for (const route of held) await route.continue()
      await expect(shown).toHaveJSProperty('complete', true)
      const after = await shown.boundingBox()
      expect(Math.abs(after!.width - before!.width)).toBeLessThanOrEqual(1)
      expect(Math.abs(after!.height - before!.height)).toBeLessThanOrEqual(1)
    })

    test('the color mode menu switches the hero screenshot', async ({ page }) => {
      await page.emulateMedia({ colorScheme: 'light' })
      await page.setViewportSize({ width: 1440, height: 900 })
      await page.goto(`/${locale}`)
      const shown = page.locator('img').locator('visible=true')
      await expect(shown).toHaveJSProperty('complete', true)
      expect(await shown.evaluate((img: HTMLImageElement) => img.currentSrc)).toContain('-light-1440')
      await page
        .getByRole('banner')
        .getByRole('button', { name: /^(Theme|Darstellung)/ })
        .click()
      await page.getByRole('menuitemradio', { name: locale === 'en-US' ? 'Dark' : 'Dunkel' }).click()
      await expect(shown).toHaveCount(1)
      await expect(shown).toHaveJSProperty('complete', true)
      expect(await shown.evaluate((img: HTMLImageElement) => img.currentSrc)).toContain('-dark-1440')
    })

    test('has no horizontal scroll at 360 pixels', async ({ page }) => {
      await page.setViewportSize({ width: 360, height: 780 })
      await page.goto(`/${locale}`)
      await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
      expect(overflow).toBeLessThanOrEqual(0)
    })

    test('has no picture that could shift the layout', async ({ page }) => {
      await page.goto(`/${locale}`)
      // The only images are the hero screenshots, and each reserves its box by width and height.
      const images = page.locator('img')
      await expect(images).toHaveCount(2)
      for (const image of await images.all()) {
        await expect(image).toHaveAttribute('width', /^\d+$/)
        await expect(image).toHaveAttribute('height', /^\d+$/)
      }
    })
  })
}

// Loads a page and holds back its scripts. What the page shows now is what the prerendered HTML
// and the script in the head make of it, before the application runs. The returned function lets
// the application run.
async function holdScripts(page: Page, url: string) {
  const held: Route[] = []
  // Only the scripts of the build wait. A stylesheet that waits would hold back the scripts after it.
  let released = false
  await page.route('**/_nuxt/*.js', (route) => {
    if (released) void route.continue()
    else held.push(route)
  })
  await page.goto(url, { waitUntil: 'commit' })
  await page.locator('footer').waitFor({ state: 'attached' })
  return async () => {
    released = true
    for (const route of held) await route.continue()
    await page.waitForLoadState('networkidle')
  }
}

const shownThemeIcons = (page: Page) =>
  page
    .locator('[class*="theme-icon-"]:visible')
    .evaluateAll((icons) => icons.map((i) => /theme-icon-(\w+)/.exec(i.getAttribute('class')!)![1]))

test('the language control is the flag named for the current locale and switching keeps the page', async ({
  page,
}) => {
  await page.setViewportSize({ width: 360, height: 780 })
  const run = await holdScripts(page, '/de-DE')
  // Before the application runs: the server rendered the flag and the name of the locale.
  const german = page.getByRole('banner').getByRole('button', { name: 'Sprache: Deutsch' })
  await expect(german).toBeVisible()
  await expect(german.locator('svg[aria-hidden="true"]')).toHaveCount(1)
  await expect(german.locator('svg rect[fill="#dd0000"]')).toHaveCount(1)
  await run()

  await german.click()
  await page.getByRole('menuitemradio', { name: 'English' }).click()
  await expect(page).toHaveURL(/\/en-US$/)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(pages[0]!.heading)
  const english = page.getByRole('banner').getByRole('button', { name: 'Language: English' })
  await expect(english).toBeVisible()
  await english.click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await expect(page).toHaveURL(/\/de-DE$/)
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(pages[1]!.heading)
  await expect(page.getByRole('banner').getByRole('button', { name: 'Sprache: Deutsch' })).toBeVisible()
})

test('the language list marks the current language and names each language in its own words', async ({
  page,
}) => {
  await page.goto('/en-US')
  await page.getByRole('banner').getByRole('button', { name: 'Language: English' }).click()
  await expect(page.getByRole('menuitemradio', { name: 'English' })).toBeChecked()
  await expect(page.getByRole('menuitemradio', { name: 'Deutsch' })).not.toBeChecked()
})

for (const choice of ['light', 'dark', 'system'] as const) {
  test(`the color mode control shows the icon of the stored choice ${choice} before the first script`, async ({
    page,
  }) => {
    await page.addInitScript(
      ([key, value]) =>
        value === 'system' ? localStorage.removeItem(key!) : localStorage.setItem(key!, value!),
      ['ui-color-mode', choice],
    )
    const run = await holdScripts(page, '/en-US')
    expect(await shownThemeIcons(page)).toEqual([choice])
    await run()
    // The application agrees: same icon.
    expect(await shownThemeIcons(page)).toEqual([choice])
    await expect(page.getByRole('banner').getByRole('button', { name: 'Theme' })).toBeVisible()
  })
}

test('the color mode control updates at once, changes the page, and survives a reload', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'light' })
  await page.goto('/en-US')
  const html = page.locator('html')
  expect(await shownThemeIcons(page)).toEqual(['system'])
  await expect(html).not.toHaveClass(/dark/)

  const choose = async (name: string) => {
    await page
      .getByRole('banner')
      .getByRole('button', { name: /^Theme/ })
      .click()
    await page.getByRole('menuitemradio', { name }).click()
  }

  const themes = page.locator('meta[name="theme-color"]')
  await expect(themes).toHaveCount(2)
  const theme = themes.first()
  const touch = page.locator('link[rel="apple-touch-icon"]')
  await expect(page.locator('link[rel="manifest"]')).toHaveCount(0)
  await choose('Dark')
  await expect(theme).toHaveAttribute('content', colors.dark)
  await expect(touch).toHaveAttribute('href', '/apple-touch-icon-dark.png')
  await expect(html).toHaveClass(/dark/)
  expect(await shownThemeIcons(page)).toEqual(['dark'])

  const run = await holdScripts(page, '/en-US')
  expect(await shownThemeIcons(page)).toEqual(['dark'])
  await run()
  await expect(html).toHaveClass(/dark/)

  await expect(theme).toHaveAttribute('content', colors.dark)
  await choose('Light')
  await expect(theme).toHaveAttribute('content', colors.light)
  await expect(touch).toHaveAttribute('href', '/apple-touch-icon.png')
  expect(await shownThemeIcons(page)).toEqual(['light'])
  await expect(html).not.toHaveClass(/dark/)

  await choose('System')
  expect(await shownThemeIcons(page)).toEqual(['system'])
  await expect(html).not.toHaveClass(/dark/)
})

test('the color mode menu lists light, dark and system and marks the current one', async ({ page }) => {
  await page.goto('/en-US')
  await page
    .getByRole('banner')
    .getByRole('button', { name: /^Theme/ })
    .click()
  await expect(page.getByRole('menuitemradio', { name: 'System' })).toBeChecked()
  await expect(page.getByRole('menuitemradio')).toHaveCount(3)
})

test('the header has the documentation, the language, the color mode and the repository, in that order', async ({
  page,
}) => {
  await page.goto('/en-US')
  await expect(page.getByRole('banner').getByRole('button', { name: 'Theme' })).toBeVisible()
  const names = await page
    .getByRole('banner')
    .locator('a, button')
    .evaluateAll((items) => items.map((i) => i.getAttribute('aria-label') ?? i.textContent?.trim()))
  expect(names).toEqual([
    'Calbridge, to the top of the page',
    'Documentation',
    'Language: English',
    'Theme',
    'Source repository on GitHub',
  ])
})

test('the system theme follows the preference of the browser', async ({ page }) => {
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.goto('/de-DE')
  await expect(page.locator('html')).toHaveClass(/dark/)
})

test.describe('the root address', () => {
  test.use({ locale: 'de-DE' })

  test('sends a browser in German to the German page', async ({ page }) => {
    await page.goto('/')
    await expect(page).toHaveURL(/\/de-DE$/)
  })
})

test.describe('the root address in another language', () => {
  test.use({ locale: 'fr-FR' })

  test('sends the rest to English', async ({ page }) => {
    await page.goto('/')
    await expect(page).toHaveURL(/\/en-US$/)
  })
})

test('the root page links both languages without a script', async ({ browser, baseURL }) => {
  const context = await browser.newContext({ javaScriptEnabled: false, baseURL })
  const page = await context.newPage()
  await page.goto('/')
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Calbridge')
  await expect(page.getByRole('link', { name: 'Deutsch' })).toHaveAttribute('href', '/de-DE')
  await expect(page.getByRole('link', { name: 'English' })).toHaveAttribute('href', '/en-US')
  await expect(page.locator('meta[name="theme-color"][media]')).toHaveCount(2)
  await expect(page.locator('link[rel="apple-touch-icon"]')).toHaveAttribute('href', '/apple-touch-icon.png')
  // The script and the style of the page are inline, and the file server allows them by their
  // hashes. No style attribute, which a hash cannot allow.
  await expect(page.locator('script:not([src])')).toHaveCount(1)
  await expect(page.locator('script[src], link[rel="stylesheet"], [style]')).toHaveCount(0)
  await expect(page.locator('meta[name="robots"]')).toHaveAttribute('content', /noindex/)
  await context.close()
})

test('an unknown address answers 404 with the page of the site', async ({ page }) => {
  const response = await page.goto('/no-such-page')
  expect(response?.status()).toBe(404)
  await expect(page.locator('link[rel="icon"]')).toHaveAttribute('href', '/favicon.svg')
  await expect(page.locator('link[rel="apple-touch-icon"]')).toHaveCount(1)
  await expect(page.getByRole('contentinfo').getByText('dev', { exact: true })).toBeVisible()
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
})

test('robots.txt names the sitemap index, which lists one sitemap for each locale', async ({ request }) => {
  const robots = await request.get('/robots.txt')
  expect(await robots.text()).toContain('Sitemap: https://calbridge.de/sitemap.xml')
  const index = await (await request.get('/sitemap.xml')).text()
  for (const locale of ['en-US', 'de-DE']) {
    expect(index).toContain(`<loc>https://calbridge.de/sitemap-${locale}.xml</loc>`)
    const sitemap = await (await request.get(`/sitemap-${locale}.xml`)).text()
    expect(sitemap).toContain(`<loc>https://calbridge.de/${locale}</loc>`)
    expect(sitemap).toContain('hreflang="x-default" href="https://calbridge.de/en-US"')
  }
})

test('works with the keyboard: the first stop skips to the content', async ({ page }) => {
  await page.goto('/en-US')
  await page.keyboard.press('Tab')
  const skip = page.getByRole('link', { name: 'Skip to the content' })
  await expect(skip).toBeFocused()
  await page.keyboard.press('Enter')
  await expect(page).toHaveURL(/#main$/)
})

test('the title and the description differ between the languages', async ({ page }) => {
  const heads: { title: string; description: string; canonical: string; alternates: string[] }[] = []
  for (const { locale } of pages) {
    await page.goto(`/${locale}`)
    heads.push({
      title: await page.title(),
      description: (await page.locator('meta[name="description"]').getAttribute('content')) ?? '',
      canonical: (await page.locator('link[rel="canonical"]').getAttribute('href')) ?? '',
      alternates: await page
        .locator('link[rel="alternate"][hreflang]')
        .evaluateAll((links) => links.map((l) => `${l.getAttribute('hreflang')} ${l.getAttribute('href')}`)),
    })
  }
  expect(new Set(heads.map((head) => head.title)).size).toBe(2)
  expect(new Set(heads.map((head) => head.description)).size).toBe(2)
  for (const head of heads) {
    expect(head.canonical).toMatch(/^https:\/\//)
    expect(head.alternates).toEqual([
      'en-US https://calbridge.de/en-US',
      'de-DE https://calbridge.de/de-DE',
      'x-default https://calbridge.de/en-US',
    ])
  }
})

test('the language choice survives a reload and shows the flag of the language', async ({ page }) => {
  await page.goto('/en-US')
  await page.getByRole('banner').getByRole('button', { name: 'Language: English' }).click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await expect(page).toHaveURL(/\/de-DE$/)
  await page.reload()
  const german = page.getByRole('banner').getByRole('button', { name: 'Sprache: Deutsch' })
  await expect(german.locator('svg rect[fill="#dd0000"]')).toHaveCount(1)
})

test('localized pages and the selector serve brand assets under a prefix', async ({ request }) => {
  for (const route of ['/site/', '/site/en-US', '/site/de-DE']) {
    const html = await (await request.get(route)).text()
    expect(html).toContain('href="/site/favicon.svg"')
    expect(html).toContain('href="/site/apple-touch-icon.png"')
    expect(html).not.toContain('rel="manifest"')
    expect(html.match(/name="theme-color"/g)).toHaveLength(2)
  }
  const icon = await request.get('/site/favicon.svg')
  expect(icon.headers()['content-type']).toContain('image/svg+xml')
  expect(await icon.text()).toContain('prefers-color-scheme: dark')
  const touch = await request.get('/site/apple-touch-icon-dark.png')
  expect(touch.headers()['content-type']).toBe('image/png')
  expect((await touch.body()).toString('ascii', 1, 4)).toBe('PNG')
})

for (const { locale } of pages) {
  for (const path of ['imprint', 'privacy']) {
    test(`${locale} ${path} resolves the display name`, async ({ page }) => {
      await page.goto(`/${locale}/${path}`)
      await expect(page).toHaveTitle(/ \| Calbridge$/)
      await expect(page.locator('meta[name="description"]')).toHaveAttribute('content', /Calbridge/)
      await expect(page.locator('body')).not.toContainText('app.name')
      if (path === 'privacy') await expect(page.locator('main')).toContainText('Calbridge')
    })
  }
}
