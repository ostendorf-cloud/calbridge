// SPDX-License-Identifier: Elastic-2.0
import { expect, test, type Page } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'

// The body of every request for a deletion.
function deletionRequests(page: Page) {
  const bodies: unknown[] = []
  page.on('request', (req) => {
    if (req.method() === 'POST' && req.url().endsWith('/accounts/current/deletion'))
      bodies.push(req.postDataJSON())
  })
  return bodies
}

for (const locale of ['en-US', 'de-DE']) {
  const de = locale === 'de-DE'

  const remove = de ? 'Konto löschen' : 'Delete account'
  const send = de ? 'Link senden' : 'Send link'
  const withdraw = de ? 'Anfrage zurückziehen' : 'Withdraw request'
  const confirmTitle = de ? 'Kurz bestätigen, dass du es bist' : "Confirm that it's you"
  const byPassword = de ? 'Mit Passwort bestätigen' : 'Confirm with password'
  const again = de ? 'Erneut anmelden' : 'Sign in again'

  async function openDeletion(page: Page, mode: string) {
    await page.request.post('/__mock/reset?mode=' + mode)
    await page.setViewportSize({ width: 360, height: 740 })
    await page.emulateMedia({ colorScheme: de ? 'dark' : 'light' })
    await page.goto('/' + locale + '/account?panel=delete')
    await page.getByRole('button', { name: remove, exact: true }).press('Enter')
    return page.getByRole('button', { name: send, exact: true })
  }

  test('a password is asked for after the request in ' + locale, async ({ page }) => {
    const bodies = deletionRequests(page)
    const request = await openDeletion(page, '')
    await request.press('Enter')
    const confirm = page.getByRole('dialog', { name: confirmTitle })
    // The first method has the focus, and cancel gives it back without a request.
    await expect(
      confirm.getByRole('button', { name: de ? 'Mit Passkey bestätigen' : 'Confirm with passkey' }),
    ).toBeFocused()
    await expectAccessible(page)
    await page.keyboard.press('Escape')
    await expect(confirm).toBeHidden()
    await expect(request).toBeFocused()
    expect(bodies).toEqual([])

    await request.press('Enter')
    await confirm.getByRole('button', { name: byPassword }).press('Enter')
    const password = confirm.locator('input[type=password]')
    await expect(password).toBeFocused()
    await password.press('Enter')
    await expect(confirm).toBeVisible()
    expect(bodies).toEqual([])
    await password.fill('wrong-password')
    await password.press('Enter')
    await expect(confirm.getByRole('status')).toHaveText(
      de ? 'Prüfe deine Anmeldedaten.' : 'Check your sign-in details.',
    )
    await expect(password).toHaveValue('')
    await expect(page.getByRole('button', { name: withdraw })).toHaveCount(0)
    await expectAccessible(page)
    await password.fill('fixture')
    await password.press('Enter')
    await expect(page.getByRole('button', { name: withdraw })).toBeVisible()
    expect(bodies).toEqual([{ current_password: 'wrong-password' }, { current_password: 'fixture' }])
  })
  test('a recent sign-in is enough without another method in ' + locale, async ({ page }) => {
    const bodies = deletionRequests(page)
    const request = await openDeletion(page, 'method-free')
    await expectAccessible(page)
    await request.press('Enter')
    await expect(page.getByRole('button', { name: withdraw })).toBeVisible()
    await expect(page.getByRole('dialog', { name: confirmTitle })).toHaveCount(0)
    expect(bodies).toEqual([{}])
    await page.getByRole('button', { name: withdraw }).press('Enter')
    await expect(page.getByRole('button', { name: remove, exact: true })).toBeEnabled()
  })
  test('an old sign-in leads to the sign-in page in ' + locale, async ({ page }) => {
    const bodies = deletionRequests(page)
    const request = await openDeletion(page, 'stale')
    await request.press('Enter')
    const confirm = page.getByRole('dialog', { name: confirmTitle })
    const signIn = confirm.getByRole('button', { name: again, exact: true })
    await expect(signIn).toBeFocused()
    await expect(confirm).toContainText(
      de ? 'Deine Anmeldung ist zu lange her' : 'You signed in too long ago',
    )
    await expectAccessible(page)
    await page.keyboard.press('Escape')
    await expect(confirm).toBeHidden()
    await expect(request).toBeFocused()

    // A failed sign-out keeps the session and the dialog, and the button works again.
    await request.press('Enter')
    await page.route('**/auth/v1/sessions/current', (route) =>
      route.request().method() === 'DELETE'
        ? route.fulfill({ status: 500, json: { code: 'internal' } })
        : route.fallback(),
    )
    await signIn.press('Enter')
    await expect(confirm.getByRole('status')).toHaveText(
      de ? 'Das hat nicht geklappt. Bitte versuche es erneut.' : 'Something went wrong. Please try again.',
    )
    await expect(signIn).toBeFocused()
    await page.unroute('**/auth/v1/sessions/current')
    await signIn.press('Enter')
    await expect(page).toHaveURL(new RegExp('/' + locale + '/sign-in$'))
    await expect(page.getByRole('heading', { level: 1, name: de ? 'Anmelden' : 'Sign in' })).toBeVisible()
    expect((await page.request.get('/v1/me')).status()).toBe(401)
    expect(bodies).toEqual([{}, {}])
    const state = await (await page.request.get('/auth/v1/accounts/current/deletion')).json()
    expect(state).toMatchObject({ pending: false })
  })
  test('request and withdraw deletion in ' + locale, async ({ page, request }) => {
    await request.post('/__mock/reset')
    await page.setViewportSize({ width: 360, height: 740 })
    await page.emulateMedia({ colorScheme: de ? 'dark' : 'light' })
    await page.goto('/' + locale + '/account?panel=delete')
    await page.getByRole('button', { name: remove, exact: true }).press('Enter')
    const dialog = page.getByRole('dialog').last()
    await expect(dialog).toContainText('Microsoft')
    await expect(dialog.getByRole('link')).toHaveAttribute('href', '/v1/me/export')
    await expectAccessible(page)
    await dialog.getByRole('button', { name: send }).click()
    const confirm = page.getByRole('dialog', { name: confirmTitle })
    await confirm.getByRole('button', { name: byPassword }).click()
    await confirm.locator('input[type=password]').fill('fixture')
    await confirm.getByRole('button', { name: byPassword }).click()
    await page.getByRole('button', { name: withdraw }).click()
    await expect(page.getByRole('button', { name: remove, exact: true })).toBeEnabled()
  })
  test('confirmation is explicit and preserves another session in ' + locale, async ({ page, request }) => {
    await request.post('/__mock/reset')
    await page.setViewportSize({ width: 360, height: 740 })
    await page.emulateMedia({ colorScheme: de ? 'dark' : 'light' })
    let confirmations = 0
    page.on('request', (req) => {
      if (req.url().endsWith('/account-deletions/confirm')) confirmations++
    })
    const link = '/' + locale + '/account-deletion#' + 'a'.repeat(43)
    await page.goto(link)
    const confirm = page.getByRole('button', {
      name: de ? 'Konto endgültig löschen' : 'Delete account for good',
    })
    await expect(confirm).toBeEnabled()
    await expect(page).toHaveURL(/account-deletion$/)
    expect(confirmations).toBe(0)
    await expectAccessible(page)
    await confirm.press('Enter')
    await expect(confirm).toHaveCount(0)
    expect(confirmations).toBe(1)
    await page.goto('/' + locale + '/account?panel=delete')
    await expect(page.getByRole('button', { name: remove, exact: true })).toBeEnabled()
    await page.goto(link)
    await expect(page.getByRole('status').filter({ hasText: de ? /Link/ : /no longer works/ })).toBeVisible()
  })
}
test('without mail the session ends on submission', async ({ page, request }) => {
  await request.post('/__mock/reset?mode=immediate')
  await page.goto('/en-US/account?panel=delete')
  await page.getByRole('button', { name: 'Delete account', exact: true }).click()
  const dialog = page.getByRole('dialog').last()
  await expect(dialog).toContainText('at once')
  await dialog.getByRole('button', { name: 'Delete account', exact: true }).click()
  const confirm = page.getByRole('dialog', { name: "Confirm that it's you" })
  await confirm.getByRole('button', { name: 'Confirm with password' }).click()
  await confirm.locator('input[type=password]').fill('fixture')
  await confirm.getByRole('button', { name: 'Confirm with password' }).click()
  await expect(page).toHaveURL(/sign-in$/)
})
