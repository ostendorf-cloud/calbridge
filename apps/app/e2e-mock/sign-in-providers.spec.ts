// SPDX-License-Identifier: Elastic-2.0
import { expect, test, type Page } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'

async function signedOut(page: Page) {
  await page.route('**/v1/me', (route) =>
    route.fulfill({
      status: 401,
      contentType: 'application/problem+json',
      json: { status: 401, title: 'Sign in', type: 'about:blank', code: 'unauthenticated' },
    }),
  )
  await page.route('**/auth/v1/sessions/current', (route) =>
    route.fulfill({ status: 401, json: { code: 'unauthorized' } }),
  )
}

for (const locale of ['en-US', 'de-DE']) {
  test('full-page provider sign-in and cancellation in ' + locale, async ({ page }) => {
    await signedOut(page)
    await page.emulateMedia({ colorScheme: locale === 'de-DE' ? 'dark' : 'light' })
    const external: string[] = []
    page.on('request', (req) => {
      if (
        req.resourceType() === 'image' &&
        new URL(req.url()).protocol.startsWith('http') &&
        new URL(req.url()).origin !== new URL(page.url()).origin
      )
        external.push(req.url())
    })
    await page.setViewportSize({ width: 360, height: 740 })
    await page.route('**/auth/v1/sessions/oidc/start', (route) =>
      route.fulfill({
        json: {
          authorization_url: 'https://login.example.org/authorize',
          attempt_id: '0197f2a0-0000-7000-8000-000000000003',
        },
      }),
    )
    await page.route('https://login.example.org/authorize', (route) => route.fulfill({ body: 'Provider' }))
    await page.goto('/' + locale + '/sign-in')
    const button = page.getByRole('button', { name: /Microsoft/ })
    const label = (name: string) => (locale === 'de-DE' ? `Mit ${name} anmelden` : `Sign in with ${name}`)
    for (const name of ['Google', 'Microsoft', 'Keycloak', 'Apple']) {
      const provider = page.getByRole('button', { name: label(name), exact: true })
      await expect(provider.locator('img:visible')).toHaveCount(1)
      expect((await provider.boundingBox())?.height).toEqual((await button.boundingBox())?.height)
    }
    await expect(button).toBeVisible()
    await expect(page.locator('input[type=email]')).toBeVisible()
    await expect(page.locator('input[type=password]')).toBeVisible()
    await expect(
      page.getByText(locale === 'en-US' ? 'Forgot password?' : 'Passwort vergessen?', { exact: true }),
    ).toBeVisible()
    await expect(page.locator('h1')).toBeFocused()
    await expect(page.getByRole('button', { name: /Language:|Sprache:/ })).toHaveCount(1)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360)
    await expectAccessible(page)
    expect(external).toEqual([])
    const request = page.waitForRequest('**/auth/v1/sessions/oidc/start')
    await button.click()
    expect((await request).postDataJSON()).toMatchObject({ provider: 'microsoft', redirect: true })
    await page.waitForURL('https://login.example.org/authorize')
    await page.route('**/auth/v1/oidc/results', (route) =>
      route.fulfill({ status: 403, json: { code: 'oidc_refused' } }),
    )
    await page.goto('/account/return/')
    await expect(page.getByText(/canceled|abgebrochen/i).first()).toBeVisible()
  })
  test('provider links use the shared account panel in ' + locale, async ({ page, request }) => {
    await request.post('/__mock/reset')
    await page.goto('/' + locale + '/account?panel=linked-sign-ins')
    await expect(page.getByRole('button', { name: /Keycloak/ })).toBeVisible()
    await expect(page.getByRole('button', { name: /Apple/ })).toBeVisible()
    await expect(page.getByRole('button', { name: /Microsoft/ })).toBeVisible()
    const unlink = page.getByRole('button', { name: /Google.*anna@example/ })
    await expect(unlink).not.toContainText('fixture')
    await unlink.click()
    await expect(page.getByRole('dialog').last().locator('form')).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page.getByRole('dialog').locator('form')).toHaveCount(0)
    await page.getByRole('button', { name: /Keycloak/ }).click()
    await expect(page.getByRole('dialog').last().locator('form')).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(page).toHaveURL('/' + locale + '/account?panel=linked-sign-ins')
  })
}
test('only configured providers appear', async ({ page }) => {
  await signedOut(page)
  await page.route('**/auth/v1/sign-in-methods', (route) =>
    route.fulfill({
      json: {
        signup: false,
        signup_mode: 'invitation_only',
        providers: [{ id: 'microsoft', display_name: 'Microsoft', kind: 'microsoft' }],
      },
    }),
  )
  await page.goto('/en-US/sign-in')
  await expect(page.getByRole('button', { name: /Microsoft/ })).toBeVisible()
  await expect(page.getByRole('button', { name: /Google|Apple/ })).toHaveCount(0)
})

for (const invited of [true, false]) {
  test(
    'provider return uses the ' + (invited ? 'invitation' : 'account') + ' language',
    async ({ page, request }) => {
      await request.post('/__mock/reset')
      const me = await (await request.get('/v1/me')).json()
      const person = await (await request.get('/auth/v1/sessions/current')).json()
      const changes: string[] = []
      await page.route('**/v1/me', (route) => {
        if (route.request().method() === 'PATCH') changes.push(route.request().postDataJSON().locale)
        return route.fulfill({ json: { ...me, locale: changes[0] ?? 'de' } })
      })
      let verified = invited
      const challenge = 'C'.repeat(43)
      await page.route('**/auth/v1/sessions/current', (route) =>
        verified ? route.continue() : route.fulfill({ status: 401, json: { code: 'unauthorized' } }),
      )
      await page.route('**/auth/v1/sessions/complete', (route) => {
        expect(route.request().postDataJSON()).toMatchObject({ challenge, recovery_code: 'demo-recovery' })
        verified = true
        return route.fulfill({ json: person })
      })
      let redeemed = 0
      await page.route('**/auth/v1/oidc/results', (route) => {
        redeemed++
        if (!invited)
          return route.fulfill({
            status: 202,
            json: { kind: 'login', challenge, expires_at: new Date(Date.now() + 60000).toISOString() },
          })
        return route.fulfill({ json: person })
      })
      await page.addInitScript(
        (destination) => {
          sessionStorage.setItem(
            'accounts:provider:/auth',
            JSON.stringify({
              action: 'provider',
              target: 'microsoft',
              flow: 'login',
              path: '/sign-in/return',
              destination,
              attempt: '0197f2a0-0000-7000-8000-000000000003',
              expires: Date.now() + 60000,
            }),
          )
        },
        invited ? '/en-US/invite' : '/en-US',
      )
      await page.goto(invited ? '/sign-in/return/' : '/sign-in/return')
      if (!invited) {
        await page.getByRole('button', { name: 'Recovery code' }).click()
        await page.getByLabel('Recovery code').fill('demo-recovery')
        expect(changes).toEqual([])
        await page.getByRole('button', { name: 'Verify code' }).click()
      }
      await expect(page).toHaveURL(new RegExp('/' + (invited ? 'en-US' : 'de-DE') + '/calendars'))
      expect(redeemed).toBe(1)
      expect(changes).toEqual(invited ? ['en'] : [])
    },
  )
}

test('retry a stale return without redeeming it', async ({ page }) => {
  await signedOut(page)
  await page.goto('/account/return?old=1#expired')
  await expect(page.getByText('Start sign-in again.')).toBeVisible()
  await expect(page).toHaveURL(/\/account\/return$/)
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)
  await expect(page.locator('input[type=password]')).toBeVisible()
})
