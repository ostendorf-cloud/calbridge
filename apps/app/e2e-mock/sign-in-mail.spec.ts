// SPDX-License-Identifier: Elastic-2.0
import { expect, test } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'

const english = { linkLocale: 'en-US', heading: 'Sign in', button: 'Sign in with this link' }
const german = { linkLocale: 'de-DE', heading: 'Anmelden', button: 'Mit diesem Link anmelden' }

for (const { invited, browserLocale, linkLocale, heading, button } of [
  { invited: true, browserLocale: 'de-DE', ...english },
  { invited: false, browserLocale: 'en-US', ...english },
  { invited: false, browserLocale: 'de-DE', ...german },
]) {
  test.describe(`${linkLocale} email link for an ${invited ? 'invitation' : 'account'}`, () => {
    test.use({ locale: browserLocale })
    test('shows the link language before switching to the account language', async ({ page, request }) => {
      await request.post('/__mock/reset')
      const me = await (await request.get('/v1/me')).json()
      const person = await (await request.get('/auth/v1/sessions/current')).json()
      let signedIn = false
      let language = ''
      const changes: string[] = []
      await page.route('**/auth/v1/sessions/current', (route) =>
        signedIn
          ? route.fulfill({ json: person })
          : route.fulfill({ status: 401, json: { code: 'unauthorized' } }),
      )
      await page.route('**/v1/me', (route) => {
        if (route.request().method() === 'PATCH') changes.push(route.request().postDataJSON().locale)
        return route.fulfill({ json: { ...me, locale: invited && language === 'en-US' ? 'en' : 'de' } })
      })
      await page.route('**/auth/v1/email-sign-ins/confirm', (route) => {
        language = route.request().headers()['accept-language'] ?? ''
        signedIn = true
        return route.fulfill({ json: person })
      })
      await page.addInitScript((tag) => localStorage.setItem('ui-locale', tag), browserLocale)
      const path = `/account-mail${invited ? '/' : ''}?action=mailLogin&locale=${linkLocale}`
      await page.goto(path + '#' + 'A'.repeat(43))
      await expect(page.getByRole('heading', { level: 1, name: heading, exact: true })).toBeVisible()
      const confirm = page.getByRole('button', { name: button, exact: true })
      await expect(confirm).toBeVisible()
      await expect(page.locator('html')).toHaveAttribute('lang', linkLocale)
      await expect(page).toHaveURL(path)
      expect(await page.evaluate(() => localStorage.getItem('ui-locale'))).toBe(browserLocale)
      await expectAccessible(page)
      if (linkLocale === 'de-DE') {
        for (let presses = 0; presses < 15; presses += 1) {
          await page.keyboard.press('Tab')
          if (await confirm.evaluate((element) => element === document.activeElement)) break
        }
        await expect(confirm).toBeFocused()
        await page.keyboard.press('Enter')
      } else {
        await confirm.click()
      }
      const tag = invited ? 'en-US' : 'de-DE'
      await expect(page).toHaveURL(new RegExp('/' + tag + '/calendars'))
      expect(language).toBe(linkLocale)
      expect(new URL(page.url()).hash).toBe('')
      expect(await page.evaluate(() => localStorage.getItem('ui-locale'))).toBe(tag)
      expect(changes).toEqual([])
    })
  })
}

test('the invitation page sends its language with the email request', async ({ page }) => {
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
  await page.route('**/auth/v1/invitations/preview', (route) =>
    route.fulfill({ json: { status: 'open', inviter: 'calbridge', purpose: 'calbridge' } }),
  )
  await page.route('**/auth/v1/email-sign-ins', (route) => route.fulfill({ status: 202 }))
  const token = 'A'.repeat(43)
  await page.goto('/en-US/invite#' + token)
  const button = { name: 'Send a sign-in link' }
  await page.getByRole('button', button).click()
  const dialog = page.locator('form')
  await dialog.getByRole('textbox').fill('first@example.org')
  const request = page.waitForRequest('**/auth/v1/email-sign-ins')
  await dialog.getByRole('button', button).click()
  const sent = await request
  expect(sent.headers()['accept-language']).toBe('en-US')
  expect(sent.postDataJSON()).toMatchObject({ invited_signup: { token } })
})

for (const slash of ['', '/']) {
  test('invalid deletion links and reload at /account-mail' + slash, async ({ page }) => {
    const path = '/account-mail' + slash + '?action=deletion'
    const requests: string[] = []
    await page.route('**/auth/v1/sessions/current', (route) =>
      route.fulfill({ status: 401, json: { code: 'unauthorized' } }),
    )
    await page.route('**/auth/v1/account-deletions/*', (route) => {
      requests.push(new URL(route.request().url()).pathname)
      return route.fulfill({ json: { email: 'first@example.org' } })
    })
    await page.addInitScript((tag) => localStorage.setItem('ui-locale', tag), slash ? 'de-DE' : 'en-US')
    const heading = page.locator('h1')
    async function expectInvalidLink() {
      await expect(heading).toHaveCount(1)
      await expect(heading).toBeFocused()
      await expect(page.locator('main [role="status"]')).toContainText(
        slash ? 'Dieser Link funktioniert nicht mehr' : 'This link no longer works',
      )
      await expect(page.locator('main button')).toHaveCount(0)
    }
    for (const fragment of ['', '#bad']) {
      await page.goto('about:blank')
      await page.goto(path + fragment)
      await expectInvalidLink()
      await expect(page).toHaveURL(path)
    }
    expect(requests).toEqual([])
    await page.goto('about:blank')
    await page.goto(path + '#' + 'A'.repeat(43))
    await expect(page.getByText('first@example.org')).toBeVisible()
    await expect(page).toHaveURL(path)
    await page.reload()
    await expectInvalidLink()
    expect(requests).toEqual(['/auth/v1/account-deletions/preview'])
  })
}

test.describe('a link opened by a signed-in person', () => {
  const token = 'A'.repeat(43)
  test.beforeEach(({ request }) => request.post('/__mock/reset').then(() => undefined))

  test('confirms the email address and leads on to the app', async ({ page }) => {
    const tokens: string[] = []
    await page.route('**/auth/v1/email-confirmations/confirm', (route) => {
      tokens.push(route.request().postDataJSON().token)
      return route.fulfill({ status: 204 })
    })
    await page.goto('/account-mail?action=confirmEmail#' + token)
    const name = 'Confirm email address'
    await expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeFocused()
    await expect(page).toHaveTitle(name + ' - Calbridge')
    const main = page.getByRole('main')
    await expect(main.getByRole('button')).toHaveText([name, 'Cancel'])
    // The link can belong to another account, so the page does not name the one of the session.
    await expect(main).not.toContainText('@')
    await expectAccessible(page)
    await main.getByRole('button', { name }).click()
    await expect(main.getByRole('status')).toHaveText('The email address is confirmed.')
    await expect(main.getByRole('status')).toBeFocused()
    expect(tokens).toEqual([token])
    await main.getByRole('link', { name: 'Go to the start' }).click()
    await expect(page).toHaveURL(/\/en-US\/calendars$/)
    await expect(page.getByRole('heading', { level: 1, name: 'Calendars' })).toBeVisible()
  })

  test('says that a used link does not work, and cancel leads to the app', async ({ page }) => {
    await page.route('**/auth/v1/email-confirmations/confirm', (route) =>
      route.fulfill({ status: 400, json: { code: 'invalid' } }),
    )
    await page.goto('/account-mail?action=confirmEmail#' + token)
    const main = page.getByRole('main')
    await main.getByRole('button', { name: 'Confirm email address' }).click()
    await expect(main.getByRole('status')).toHaveText('This link is invalid or has expired.')
    await main.getByRole('button', { name: 'Cancel' }).click()
    await expect(page).toHaveURL(/\/en-US\/calendars$/)
  })

  for (const { action, used } of [
    { action: 'confirmEmail', used: false },
    { action: 'confirmEmail', used: true },
    { action: 'reset', used: false },
  ]) {
    test(`cancel of ${action} on a ${used ? 'used' : 'fresh'} link reports no success`, async ({ page }) => {
      await page.route('**/auth/v1/email-confirmations/confirm', (route) =>
        route.fulfill({ status: 400, json: { code: 'invalid' } }),
      )
      await page.goto(`/account-mail?action=${action}#${token}`)
      const main = page.getByRole('main')
      const cancel = main.getByRole('button', { name: 'Cancel' })
      await expect(cancel).toBeVisible()
      if (used) {
        await main.getByRole('button', { name: 'Confirm email address' }).click()
        await expect(main.getByRole('status')).toHaveText('This link is invalid or has expired.')
      }
      // The next page waits for the account, so the text after "Cancel" stays on the page.
      let release = () => {}
      const held = new Promise<void>((resolve) => (release = resolve))
      await page.route('**/v1/me', async (route) => {
        await held
        await route.fallback()
      })
      const waiting = page.waitForRequest('**/v1/me')
      await cancel.click()
      await waiting
      await expect(cancel).toHaveCount(0)
      await expect(main.getByRole('status')).toHaveText('')
      release()
      await expect(page).toHaveURL(/\/en-US\/calendars$/)
    })
  }

  for (const own of [true, false]) {
    test(`resets the password of ${own ? 'the same' : 'another'} account`, async ({ page, request }) => {
      const bodies: unknown[] = []
      await page.addInitScript(() => localStorage.setItem('ui-locale', 'de-DE'))
      await page.route('**/auth/v1/password-resets/confirm', async (route) => {
        bodies.push(route.request().postDataJSON())
        // The server ends every session of the account whose password changes.
        if (own) await request.post('/auth/v1/sessions/logout-all')
        return route.fulfill({ status: 204 })
      })
      await page.goto('/account-mail?action=reset#' + token)
      const name = 'Passwort zurücksetzen'
      await expect(page.getByRole('heading', { level: 1, name, exact: true })).toBeVisible()
      const main = page.getByRole('main')
      const password = main.getByLabel('Neues Passwort')
      await expect(password).toBeFocused()
      await password.fill('zu kurz')
      await password.press('Enter')
      await expect(main.getByRole('status')).toHaveText('Prüfe deine Eingaben.')
      expect(bodies).toEqual([])
      await password.fill('ein langes Passwort')
      await password.press('Enter')
      await expect(main.getByRole('status')).toContainText('Das Passwort ist geändert.')
      expect(bodies).toEqual([{ token, newPassword: 'ein langes Passwort' }])
      await main.getByRole('link', { name: own ? 'Anmelden' : 'Zur Startseite' }).click()
      await expect(page).toHaveURL(own ? /\/de-DE\/sign-in$/ : /\/de-DE\/calendars$/)
    })
  }
})
