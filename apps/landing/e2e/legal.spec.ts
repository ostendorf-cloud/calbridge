// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import { expect, test as base, type Page } from '@playwright/test'
import { browserStorage, privacySections } from '../app/legal/text'

// The server of this suite has an invented operator, and every privacy switch is on. Every test
// fails on a console error or a warning, and a violation of the Content-Security-Policy is one.
const test = base.extend({
  page: async ({ page }, use) => {
    const problems: string[] = []
    page.on('console', (message) => {
      if (message.type() === 'error' || message.type() === 'warning') problems.push(message.text())
    })
    page.on('pageerror', (error) => problems.push(error.message))
    await use(page)
    expect(problems).toEqual([])
  },
})

const locales = ['en-US', 'de-DE'] as const
const titles = {
  'en-US': { imprint: 'Imprint', privacy: 'Privacy policy' },
  'de-DE': { imprint: 'Impressum', privacy: 'Datenschutzerklärung' },
}
const blocks = {
  'en-US': [
    'Hosting on a rented server',
    'Delivery through Cloudflare',
    'Copies at Hetzner',
    'Server log files',
  ],
  'de-DE': [
    'Hosting auf einem gemieteten Server',
    'Auslieferung über Cloudflare',
    'Kopien bei Hetzner',
    'Server-Log-Dateien',
  ],
}
const days = { 'en-US': 'for up to 30 days', 'de-DE': 'bis zu 30 Tage' }
const mail = { 'en-US': 'mail server that we operate', 'de-DE': 'Mailserver verarbeitet' }
const dispute = { 'en-US': 'dispute resolution proceedings', 'de-DE': 'Streitbeilegungsverfahren' }
const cloudflare = {
  'en-US':
    'The provider is Cloudflare, Inc., 101 Townsend Street, San Francisco, CA 94107, USA. A data processing agreement is in place with Cloudflare. Cloudflare is certified under the EU-US Data Privacy Framework. In addition, the standard contractual clauses of the European Commission apply.',
  'de-DE':
    'Anbieter ist die Cloudflare, Inc., 101 Townsend Street, San Francisco, CA 94107, USA. Mit Cloudflare besteht ein Vertrag über Auftragsverarbeitung. Cloudflare ist nach dem EU-US Data Privacy Framework zertifiziert. Ergänzend gelten die Standardvertragsklauseln der EU-Kommission.',
}
const missing = {
  'en-US': 'The operator of this installation has not entered the details for this page.',
  'de-DE': 'Der Betreiber dieser Installation hat die Angaben für diese Seite nicht eingetragen.',
}
/** The address of a page, with or without the slash of a folder. */
const address = (locale: string, path: string) => new RegExp(`/${locale}${path}/?$`)

/** The page has hydrated: the menu of the language opens only then. */
async function hydrated(page: Page) {
  await expect(async () => {
    await page
      .getByRole('banner')
      .getByRole('button', { name: /^(Language|Sprache)/ })
      .click()
    await expect(page.getByRole('menuitemradio').first()).toBeVisible({ timeout: 1000 })
  }).toPass({ timeout: 15_000 })
  await page.keyboard.press('Escape')
  await expect(page.getByRole('menuitemradio')).toHaveCount(0)
}

async function expectAccessible(page: Page) {
  for (const scheme of ['light', 'dark'] as const) {
    // Each theme loads the page anew: a switch on a loaded page is measured in the middle of the
    // transition of its colors.
    await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' })
    await page.reload()
    await hydrated(page)
    const result = await new AxeBuilder({ page }).analyze()
    expect(result.violations.map((v) => `${scheme} ${v.id}: ${v.help}`)).toEqual([])
  }
}

for (const locale of locales) {
  for (const name of ['imprint', 'privacy'] as const) {
    test(`the ${name} page names the operator in ${locale}`, async ({ page }) => {
      await page.goto(`/${locale}/${name}`)
      await hydrated(page)
      const main = page.getByRole('main')
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(titles[locale][name])
      await expect(main.getByText('Example Operator').first()).toBeVisible()
      await expect(main.getByRole('link', { name: 'legal@example.com' }).first()).toBeVisible()
      expect(await page.content()).not.toContain('__ss_')
      await expectAccessible(page)
    })

    test(`the ${name} page fits a phone in ${locale}`, async ({ page }) => {
      await page.setViewportSize({ width: 360, height: 800 })
      await page.goto(`/${locale}/${name}`)
      await hydrated(page)
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
    })

    test(`the ${name} page without an operator shows one sentence in ${locale}`, async ({ page }) => {
      await page.goto(`http://127.0.0.1:${process.env.E2E_LANDING_BARE_PORT}/${locale}/${name}`)
      await hydrated(page)
      await expect(page.getByRole('heading', { level: 1 })).toHaveText(titles[locale][name])
      await expect(page.getByRole('main').getByText(missing[locale])).toBeVisible()
      await expect(
        page.getByRole('contentinfo').getByRole('link', { name: /Imprint|Impressum|Privacy|Datenschutz/ }),
      ).toHaveCount(0)
    })
  }

  test(`the imprint holds the note on consumer dispute resolution in ${locale}`, async ({ page }) => {
    await page.goto(`/${locale}/imprint`)
    await expect(page.getByRole('main')).toContainText(dispute[locale])
  })

  test(`the privacy page names the contract with Cloudflare only when its switch is on in ${locale}`, async ({
    page,
  }) => {
    await page.goto(`/${locale}/privacy`)
    await hydrated(page)
    await expect(page.locator('section#cloudflare')).toContainText(cloudflare[locale])

    await page.goto(`http://127.0.0.1:${process.env.E2E_LANDING_DIRECT_PORT}/${locale}/privacy`)
    await hydrated(page)
    const main = page.getByRole('main')
    await expect(main.getByText('Example Operator').first()).toBeVisible()
    await expect(main.locator('section#cloudflare')).toHaveCount(0)
    await expect(main).not.toContainText('Cloudflare, Inc.')
  })

  test(`the privacy page has every own section and the shared blocks in ${locale}`, async ({ page }) => {
    await page.goto(`/${locale}/privacy`)
    await hydrated(page)
    for (const heading of blocks[locale]) {
      await expect(page.getByRole('heading', { name: heading })).toBeVisible()
    }
    await expect(page.getByText(mail[locale])).toBeVisible()
    await expect(page.locator('section#copies-at-hetzner')).toContainText(days[locale])
    for (const section of privacySections[locale]) {
      const element = page.locator(`section#${section.id}`)
      await expect(element.getByRole('heading', { level: 2 })).toHaveText(section.title)
      await expect(element.locator('p')).toHaveText([...section.paragraphs])
    }
    for (const paragraph of browserStorage[locale]) {
      await expect(page.locator('section#local-storage')).toContainText(paragraph)
    }
  })
}

test('a visit stores no language, and a choice is kept without a cookie', async ({ page, context }) => {
  await page.goto('/en-US/privacy')
  await hydrated(page)
  expect(await context.cookies()).toEqual([])
  expect(await page.evaluate(() => localStorage.getItem('ui-locale'))).toBeNull()

  await page.getByRole('button', { name: 'Language: English' }).click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await page.waitForURL(address('de-DE', '/privacy'))
  expect(await page.evaluate(() => localStorage.getItem('ui-locale'))).toBe('de-DE')
  expect(await context.cookies()).toEqual([])

  for (const path of ['/', '/imprint', '/privacy']) {
    await page.goto(path)
    await page.waitForURL(address('de-DE', path === '/' ? '' : path))
  }
})

for (const [language, target] of [
  ['de-DE', 'de-DE'],
  ['fr-FR', 'en-US'],
] as const) {
  test.describe(`a browser in ${language}`, () => {
    test.use({ locale: language })

    test(`gets ${target} on the legal pages without a choice`, async ({ page }) => {
      for (const path of ['/imprint', '/privacy']) {
        await page.goto(path)
        await page.waitForURL(address(target, path))
      }
    })
  })
}
