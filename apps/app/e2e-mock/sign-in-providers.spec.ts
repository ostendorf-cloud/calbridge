// SPDX-License-Identifier: Elastic-2.0

import { expect, test, type Page } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'

// `localhost` is a secure context, so the passkey button shows, as in passkeys.spec.ts.
test.use({ baseURL: `http://localhost:${process.env.MOCK_API_PORT ?? 4373}` })

test.beforeEach(async ({ request }) => {
  const response = await request.post('/__mock/reset')
  expect(response.ok()).toBe(true)
})

const list = '**/v1/auth/providers'

async function configured(page: Page, items: string[]) {
  await page.route(list, (route) => route.fulfill({ json: { items } }))
}

async function signedOut(page: Page) {
  await page.route('**/v1/me', (route) =>
    route.fulfill({
      status: 401,
      contentType: 'application/problem+json',
      body: JSON.stringify({ title: 'A sign-in is required', status: 401, code: 'unauthenticated' }),
    }),
  )
}

const providerButtons = (page: Page) =>
  page.getByRole('button', { name: /^Sign in with (Google|Microsoft|Apple|OpenID Connect)$/ })

for (const path of ['/en-US/sign-in', '/en-US/invite#token-1', '/en-US/shares/accept#token-1']) {
  test(`shows only the configured provider on ${path}`, async ({ page }) => {
    await configured(page, ['microsoft'])
    // The sign-in and share pages offer a sign-in to a person without a session.
    if (!path.includes('invite')) await signedOut(page)
    await page.goto(path)
    await expect(page.getByRole('button', { name: 'Sign in with Microsoft' })).toBeVisible()
    await expect(providerButtons(page)).toHaveCount(1)
  })
}

test('the invite button starts the sign-in with the token', async ({ page }) => {
  await configured(page, ['microsoft'])
  await page.route('**/v1/auth/microsoft/start**', (route) =>
    route.fulfill({ contentType: 'text/html', body: '<title>Microsoft</title>' }),
  )
  await page.goto('/en-US/invite#token-1')
  const request = page.waitForRequest('**/v1/auth/microsoft/start**')
  await page.getByRole('button', { name: 'Sign in with Microsoft' }).click()
  expect(new URL((await request).url()).searchParams.get('invitation')).toBe('token-1')
})

test('a failed list keeps the passkey button and can be retried', async ({ page }) => {
  await signedOut(page)
  let fail = true
  await page.route(list, (route) =>
    fail ? route.fulfill({ status: 500 }) : route.fulfill({ json: { items: ['google'] } }),
  )
  await page.goto('/en-US/sign-in')
  await expect(page.getByRole('alert')).toContainText('This could not be loaded.')
  await expect(page.getByRole('button', { name: 'Sign in with a passkey' })).toBeEnabled()
  await expect(providerButtons(page)).toHaveCount(0)
  await expectAccessible(page)

  fail = false
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('button', { name: 'Sign in with Google' })).toBeVisible()
})

test('a list without an answer keeps the passkey button', async ({ page }) => {
  await signedOut(page)
  await page.route(list, () => {})
  await page.goto('/en-US/sign-in')
  await expect(page.getByRole('button', { name: 'Sign in with a passkey' })).toBeEnabled()
  await expect(page.getByRole('status', { name: 'Loading' })).toBeVisible()
  await expect(providerButtons(page)).toHaveCount(0)
})

test('says so when no provider is configured', async ({ page }) => {
  await signedOut(page)
  await configured(page, [])
  await page.goto('/en-US/sign-in')
  await expect(page.getByText('This server has no sign-in with Google')).toBeVisible()
  await expect(providerButtons(page)).toHaveCount(0)
})

test('the settings link an identity of each configured provider', async ({ page }) => {
  await page.route('**/v1/auth/google/link', (route) =>
    route.fulfill({ contentType: 'text/html', body: '<title>Google</title>' }),
  )
  await page.goto('/en-US/settings')
  const methods = page.getByRole('region', { name: 'Sign-in methods' })
  for (const name of ['Google', 'Microsoft', 'Apple']) {
    await expect(methods.getByRole('link', { name: `Link ${name}` })).toBeVisible()
  }
  await expectAccessible(page)

  const request = page.waitForRequest('**/v1/auth/google/link')
  await methods.getByRole('link', { name: 'Link Google' }).click()
  await request
})

test('says once that an identity is linked', async ({ page }) => {
  await page.goto('/settings/identities?linked=microsoft')
  await expect(page.getByText('The Microsoft identity is linked.')).toHaveCount(1)
  await expect(page).toHaveURL(/\/settings$/)
})

for (const locale of ['en-US', 'de-DE']) {
  test(`the development build remains visible on sign-in in ${locale}`, async ({ page }) => {
    await signedOut(page)
    await page.goto(`/${locale}/sign-in`)
    const legal = page.getByRole('navigation').filter({ hasText: 'dev' })
    await expect(legal.getByText('dev', { exact: true })).toBeVisible()
    await expect(legal.locator('li:last-child .sr-only')).toHaveText(
      locale === 'de-DE' ? 'Entwicklungsstand dev' : 'Development build dev',
    )
    await expect(legal.getByRole('link')).toHaveCount(2)
  })
}

test('the install assets follow the system and stay available on the error page', async ({ page }) => {
  await signedOut(page)
  await page.goto('/en-US/sign-in')
  for (const mode of ['light', 'dark'] as const) {
    await page.emulateMedia({ colorScheme: mode })
    const suffix = mode === 'light' ? '' : '-dark'
    const manifest = '/manifest' + suffix + '.json'
    await expect(page.locator('link[rel="manifest"]')).toHaveAttribute('href', manifest)
    const response = await page.request.get(manifest)
    expect(response.headers()['content-type']).toContain('application/json')
    const data = await response.json()
    const themes = page.locator('meta[name="theme-color"]')
    await expect(themes).toHaveCount(2)
    for (const tag of await themes.all()) await expect(tag).toHaveAttribute('content', data.theme_color)
    const touch = '/apple-touch-icon' + suffix + '.png'
    await expect(page.locator('link[rel="apple-touch-icon"]')).toHaveAttribute('href', touch)
    for (const path of [touch, ...data.icons.map((icon: { src: string }) => '/' + icon.src)]) {
      const png = await page.request.get(path)
      expect(png.headers()['content-type']).toBe('image/png')
      expect((await png.body()).toString('ascii', 1, 4)).toBe('PNG')
    }
  }
  await page.route('**/config.json', (route) => route.fulfill({ json: {} }))
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'The app cannot start' })).toBeVisible()
  await expect(page.locator('link[rel="manifest"]')).toHaveAttribute('href', '/manifest-dark.json')
  await expect(page.locator('link[rel="icon"]')).toHaveAttribute('href', '/favicon.svg')
})

for (const locale of ['de-DE', 'en-US']) {
  test(`OpenID Connect sign-in and linking in ${locale}`, async ({ page }) => {
    const label = 'Work <b> & team'
    const german = locale === 'de-DE'
    await page.route(list, (route) =>
      route.fulfill({ json: { items: ['unknown', 'oidc', 'google'], oidc_button_name: label } }),
    )
    await page.goto(`/${locale}/invite#token-1`)
    const name = german ? `Mit ${label} anmelden` : `Sign in with ${label}`
    const buttons = page.getByRole('button', { name: /^(Mit .* anmelden|Sign in with .*)$/ })
    await expect(buttons.first()).toHaveText(name)
    await expect(buttons).toHaveCount(2)
    await page.route('**/v1/auth/oidc/start**', (route) =>
      route.fulfill({ contentType: 'text/html', body: '<title>Example</title>' }),
    )
    const request = page.waitForRequest('**/v1/auth/oidc/start**')
    await buttons.first().click()
    expect(new URL((await request).url()).searchParams.get('invitation')).toBe('token-1')
    if (german) {
      await page.route('**/v1/me', async (route) => {
        const response = await route.fetch()
        await route.fulfill({ json: { ...(await response.json()), locale: 'de' } })
      })
    }
    await page.goto(`/${locale}/settings?linked=oidc`)
    const message = german ? `Die ${label}-Identität wurde verknüpft.` : `The ${label} identity is linked.`
    await expect(page.getByText(message)).toHaveCount(1)
    await expect(page).toHaveURL(/\/settings$/)
    await expect(
      page.getByRole('link', { name: german ? `${label} verknüpfen` : `Link ${label}` }),
    ).toHaveAttribute('href', /\/v1\/auth\/oidc\/link$/)
  })
}

test('OpenID Connect uses the default label when unnamed', async ({ page }) => {
  await signedOut(page)
  await configured(page, ['oidc'])
  await page.goto('/en-US/sign-in')
  await expect(page.getByRole('button', { name: 'Sign in with OpenID Connect' })).toBeVisible()
})

test('uses the generic link message when the provider list fails', async ({ page }) => {
  await page.route(list, (route) => route.fulfill({ status: 500 }))
  await page.goto('/settings/identities?linked=oidc')
  await expect(page.getByText('The OpenID Connect identity is linked.')).toHaveCount(1)
  await expect(page).toHaveURL(/\/settings$/)
})

for (const [locale, message] of [
  ['de-DE', 'kein Calbridge-Konto'],
  ['en-US', 'no Calbridge account'],
] as const) {
  test(`the sign-in error and title name Calbridge in ${locale}`, async ({ page }) => {
    await signedOut(page)
    await page.goto(`/${locale}/sign-in?error=not_registered`)
    await expect(page).toHaveTitle(/Calbridge$/)
    await expect(page.getByRole('alert')).toContainText(message)
  })
}
