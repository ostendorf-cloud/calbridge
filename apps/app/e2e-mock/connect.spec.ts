// SPDX-License-Identifier: Elastic-2.0

import { expect, test, type Page } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'
import { makeGrants } from '../mock-api/fixtures'

// The connect at Google and Microsoft on the calendars page: the hint before the person leaves, the
// failure that says the calendars may not be read, and the calendars nobody can write.

const texts = {
  'en-US': {
    section: 'Connected calendars',
    steps: /Google asks for your email address first.*both calendar boxes/,
    warning: 'Google may show a warning if it has not verified this app yet.',
    google: /not allowed to read your calendars.*viewing and downloading all calendars/,
    microsoft: /not allowed to read your calendars.*approve the access to your calendars at Microsoft/,
    again: 'Connect again',
    connect: 'Connect Google',
    readOnly: 'Read only',
  },
  'de-DE': {
    section: 'Verbundene Kalender',
    steps: /Google fragt zuerst nach deiner E-Mail-Adresse.*beide Häkchen für den Kalender/,
    warning: 'Wenn Google diese App noch nicht überprüft hat, erscheint möglicherweise eine Warnung.',
    google: /deine Kalender nicht lesen darf.*alle Kalender anzusehen und herunterzuladen/,
    microsoft: /deine Kalender nicht lesen darf.*bei Microsoft dem Zugriff/,
    again: 'Erneut verbinden',
    connect: 'Google verbinden',
    readOnly: 'Nur lesen',
  },
} as const
const locales = ['en-US', 'de-DE'] as const

test.beforeEach(async ({ request }) => {
  const response = await request.post('/__mock/reset')
  expect(response.ok()).toBe(true)
})

const configured = (page: Page, items: string[]) =>
  page.route('**/v1/connect/providers', (route) => route.fulfill({ json: { items } }))
const connected = (page: Page, items: ReturnType<typeof makeGrants>) =>
  page.route('**/v1/grants', (route) => route.fulfill({ json: { items } }))
const failure = (page: Page) => page.getByRole('alert')

for (const locale of locales) {
  const text = texts[locale]

  test(`every link to Google has the hint (${locale})`, async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 740 })
    const section = page.getByRole('region', { name: text.section })
    const connect = section.getByRole('link', { name: text.connect })

    await connected(page, [])
    await page.goto(`/${locale}/calendars`)
    await expect(connect).toHaveAccessibleDescription(text.steps)
    await expect(section.getByText(text.warning)).toHaveCount(1)
    await expectAccessible(page)

    await connected(
      page,
      makeGrants().map((grant) =>
        grant.provider === 'google'
          ? { ...grant, status: 'needs_attention', status_reason: 'reauthorize' }
          : grant,
      ),
    )
    await page.reload()
    await expect(connect).toHaveAccessibleDescription(text.steps)
    // Two Google accounts and the one of Microsoft can connect again. Only Google has the hint.
    const again = section.getByRole('link', { name: text.again })
    await expect(again).toHaveCount(3)
    await expect(again.nth(0)).toHaveAccessibleDescription(text.steps)
    await expect(again.nth(1)).toHaveAccessibleDescription(text.steps)
    await expect(again.nth(2)).toHaveAccessibleDescription('')
    await expect(section.getByText(text.warning)).toHaveCount(3)
    await expectAccessible(page)
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    )
    expect(overflow).toBeLessThanOrEqual(0)
  })

  for (const provider of ['google', 'microsoft'] as const) {
    test(`a connect at ${provider} without reading keeps its message and a link (${locale})`, async ({
      page,
    }) => {
      await page.goto(`/${locale}/calendars?connect_error=${provider}_calendar_read_required&keep=1#part`)
      await expect(page).toHaveURL(new RegExp(`/${locale}/calendars\\?keep=1#part$`))
      await expect(failure(page)).toHaveCount(1)
      await expect(failure(page)).toContainText(text[provider])
      // The message is on the page and in no toast.
      await expect(page.locator('[data-sonner-toast]')).toHaveCount(0)
      const again = failure(page).getByRole('link', { name: text.again })
      await expect(again).toHaveAttribute('href', new RegExp(`/v1/connect/${provider}/start$`))
      await expect(again).toHaveAccessibleDescription(provider === 'google' ? text.steps : '')
      await again.focus()
      await expect(again).toBeFocused()
      await expectAccessible(page)

      await page.reload()
      await expect(
        page.getByRole('region', { name: text.section }).getByRole('listitem').first(),
      ).toBeVisible()
      await expect(failure(page)).toHaveCount(0)
    })
  }

  test(`a calendar nobody can write is read only, also for its owner (${locale})`, async ({ page }) => {
    const [grant] = makeGrants()
    if (!grant) throw new Error('no grant in the fixtures')
    const [home] = grant.calendars
    if (!home) throw new Error('no calendar in the fixtures')
    await connected(page, [
      {
        ...grant,
        calendars: [
          { ...home, id: 'a', name: 'Owner writes', access_role: 'owner', writable: true },
          { ...home, id: 'b', name: 'Owner reads', access_role: 'owner', writable: false },
          {
            ...home,
            id: 'c',
            name: 'Reader',
            access_role: 'reader',
            writable: false,
            last_error_code: 'forbidden',
          },
        ],
      },
    ])
    await page.goto(`/${locale}/calendars?connected=google`)
    const rows = page.getByRole('list', { name: /anna@example\.org/ }).getByRole('listitem')
    await expect(rows).toHaveCount(3)
    await expect(rows.nth(0)).not.toContainText(text.readOnly)
    await expect(rows.nth(1)).toContainText(text.readOnly)
    await expect(rows.nth(1)).not.toContainText('·')
    await expect(rows.nth(2)).toContainText(`${text.readOnly} · `)
    await expect(rows.nth(1).getByRole('switch')).toBeEnabled()
  })
}

test('the message has no link when the server has no client for the provider', async ({ page }) => {
  await configured(page, ['microsoft'])
  await page.goto('/calendars?connect_error=google_calendar_read_required')
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
  await expect(page.getByRole('link', { name: 'Connect Microsoft 365' })).toBeVisible()
  await expect(failure(page)).toContainText('the Google account is not connected')
  await expect(failure(page).getByRole('link')).toHaveCount(0)
  await expect(page.getByText(texts['en-US'].warning)).toHaveCount(0)
})

for (const code of ['connect_failed', 'constructor']) {
  test(`the failure ${code} stays a toast`, async ({ page }) => {
    await page.goto(`/calendars?connect_error=${code}`)
    await expect(page).toHaveURL(/\/en-US\/calendars$/)
    await expect(page.locator('[data-sonner-toast]')).toContainText('The account could not be connected.')
    await expect(failure(page)).toHaveCount(0)
  })
}

test('an owned calendar that cannot be written is a source and no target', async ({ page }) => {
  await connected(
    page,
    makeGrants().map((grant) => ({
      ...grant,
      calendars: grant.calendars.map((c) => (c.name === 'Home' ? { ...c, writable: false } : c)),
    })),
  )
  await page.goto('/en-US/connections')
  await page.getByRole('button', { name: 'New connection' }).click()
  const sheet = page.getByRole('dialog', { name: 'New connection' })
  const home = 'Home (anna@example.org)'
  await expect(sheet.getByLabel('Target calendar').locator('option', { hasText: 'Work' })).toHaveCount(1)
  await expect(sheet.getByLabel('Target calendar').locator('option', { hasText: home })).toHaveCount(0)
  await sheet.getByLabel('Source calendar').selectOption({ label: home })
})

test('reconnecting from a calendar account uses the app origin', async ({ page, baseURL }) => {
  await page.route('**/config.json', async (route) => {
    const response = await route.fetch()
    await route.fulfill({
      response,
      json: { ...(await response.json()), api_url: 'https://api.example.org' },
    })
  })
  const start = `${baseURL}/v1/connect/microsoft/start`
  await page.route(start, (route) =>
    route.fulfill({ status: 302, headers: { location: '/en-US/calendars?connected=microsoft' } }),
  )

  await page.goto('/en-US/calendars')
  const reconnect = page.getByRole('link', { name: 'Connect again' })
  await expect(reconnect).toHaveJSProperty('href', start)
  await reconnect.press('Enter')
  await expect(page.getByText('The Microsoft 365 account is connected.')).toBeVisible()
})

for (const list of ['grants', 'shares'] as const) {
  test(`loading the ${list} again after a failure gives the focus to the heading`, async ({ page }) => {
    let fail = true
    await page.route(`**/v1/${list}*`, (route) =>
      fail
        ? route.fulfill({
            status: 500,
            contentType: 'application/problem+json',
            json: { type: 'about:blank', title: 'x', status: 500, code: 'internal' },
          })
        : route.fallback(),
    )
    await page.goto('/en-US/calendars')
    const retry = page.getByRole('button', { name: 'Try again' })
    const failedAgain = page.waitForResponse(`**/v1/${list}*`)
    await retry.press('Enter')
    await failedAgain
    await expect(retry).toBeFocused()

    fail = false
    await retry.press('Enter')
    await expect(retry).toHaveCount(0)
    await expect(page.getByRole('heading', { level: 1 })).toBeFocused()
  })
}
