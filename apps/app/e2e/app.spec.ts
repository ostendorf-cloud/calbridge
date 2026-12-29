// SPDX-License-Identifier: Elastic-2.0

import { expect, test, type Page } from '@playwright/test'
import { approveAtGoogle, approveAtMicrosoft, expectAccessible, signUp, uniqueEmail } from './fixtures'
import { createInvitation, putStubEvent, stubSubjects, setShareToken } from './stack'

test('the root and the unprefixed paths go to the language of the person', async ({ page }) => {
  await page.goto('/')
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeVisible()
  await expectAccessible(page)

  // The old path of an invitation is not redirected, and the invitation is not opened. The app
  // is served as a shell for every path, so what counts is what the person sees: no page of
  // the invitation. A person without a session gets the sign-in page.
  await page.goto('/invite/some-token')
  await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeVisible()
  await expect(page.getByText('You are invited')).toHaveCount(0)
})

test('the language switch keeps the page and the choice survives a reload', async ({ page }) => {
  await page.goto('/en-US/sign-in')
  await page.getByRole('button', { name: /Language/ }).click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await expect(page).toHaveURL(/\/de-DE\/sign-in$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Anmelden' })).toBeVisible()
  await page.goto('/')
  await expect(page).toHaveURL(/\/de-DE\/sign-in$/)
  await expectAccessible(page)
})

test('the color mode switch changes the theme and both themes pass the contrast check', async ({ page }) => {
  await page.goto('/en-US/sign-in')
  const html = page.locator('html')
  const choose = async (name: string) => {
    await page.getByRole('button', { name: 'Color mode' }).click()
    await page.getByRole('menuitemradio', { name }).click()
    await expect(page.getByRole('menuitemradio')).toHaveCount(0)
  }
  await choose('Light')
  await expect(html).toHaveClass(/light/)
  await expectAccessible(page)
  await choose('Dark')
  await expect(html).toHaveClass(/dark/)
  await expectAccessible(page)
})

test('an address without an invitation cannot sign in', async ({ page }) => {
  await page.goto('/en-US/sign-in')
  await page.getByRole('button', { name: 'Sign in with Google' }).click()
  await approveAtGoogle(page, uniqueEmail('stranger'))
  await expect(page).toHaveURL(/\/en-US\/sign-in\?error=not_registered$/)
  await expect(page.getByRole('alert')).toContainText('no Calbridge account yet')
  await expectAccessible(page)
})

test('an invitation makes an account, sign out ends the session', async ({ page }) => {
  const email = uniqueEmail('anna')
  await signUp(page, createInvitation(email), email)
  await expect(page.getByRole('heading', { level: 1, name: 'Calendars' })).toBeVisible()
  await expect(page.getByText('Nothing shared yet')).toBeVisible()
  await expectAccessible(page)

  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'Calendars' })).toBeVisible()

  await page.getByRole('button', { name: /Account menu/ }).click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)
  await page.goto('/en-US/calendars')
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)
})

test('a person adds a passkey, signs out and signs in with it', async ({ page }) => {
  // The virtual authenticator of Chromium is a platform key with a resident key that verifies the user.
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('WebAuthn.enable')
  await cdp.send('WebAuthn.addVirtualAuthenticator', {
    options: {
      protocol: 'ctap2',
      transport: 'internal',
      hasResidentKey: true,
      hasUserVerification: true,
      isUserVerified: true,
      automaticPresenceSimulation: true,
    },
  })
  const email = uniqueEmail('passkey')
  await signUp(page, createInvitation(email), email)

  await page.goto('/en-US/settings')
  const methods = page.getByRole('region', { name: 'Sign-in methods' })
  await expect(methods.getByRole('listitem')).toHaveCount(1)
  await page.getByRole('button', { name: 'Add a passkey' }).click()
  await expect(page.getByText('The passkey is added.')).toBeVisible()
  await expect(methods.getByRole('listitem')).toHaveCount(2)
  await expect(methods.getByText('Add at least two passkeys')).toBeVisible()
  await expectAccessible(page)

  await page.getByRole('button', { name: /Account menu/ }).click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)
  await page.getByRole('button', { name: 'Sign in with a passkey' }).click()
  await expect(page).toHaveURL(/\/en-US\/calendars$/)

  // The passkey is a sign-in method like the others: it can be removed while another one is left.
  await page.goto('/en-US/settings')
  await page.getByRole('button', { name: /^Remove the passkey added on/ }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove passkey' }).click()
  await expect(page.getByText('The passkey is removed.')).toBeVisible()
  await expect(methods.getByRole('listitem')).toHaveCount(1)
})

test('an invitation link without a token says so', async ({ page }) => {
  await page.goto('/en-US/invite')
  await expect(page.getByRole('alert')).toContainText('invitation does not work')
  await expectAccessible(page)
})

test('a person offers a share, changes its level and ends it', async ({ page }) => {
  const email = uniqueEmail('owner')
  await signUp(page, createInvitation(email), email)

  await page.getByRole('button', { name: 'Share calendars' }).first().click()
  const dialog = page.getByRole('dialog')
  await expectAccessible(page)
  await dialog.getByLabel('E-mail address').fill(uniqueEmail('guest'))
  await dialog.getByRole('button', { name: 'Send offer' }).click()
  await expect(dialog).toBeHidden()

  const offered = page.getByRole('region', { name: 'Shared by you' })
  await expect(offered.getByText('Open')).toBeVisible()
  await offered.getByRole('combobox', { name: 'Change the level' }).selectOption('details')
  await expect(offered.getByText('Level: Details')).toBeVisible()
  await expectAccessible(page)

  await offered.getByRole('button', { name: 'Withdraw offer' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Withdraw offer' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove entry' }).click()
  await expect(page.getByText('Nothing shared yet')).toBeVisible()
  await page.reload()
  await expect(page.getByText('Nothing shared yet')).toBeVisible()
})

test('a second person accepts the share with its link', async ({ browser }) => {
  const ownerMail = uniqueEmail('giver')
  const guestMail = uniqueEmail('taker')

  const owner = await (await browser.newContext()).newPage()
  await signUp(owner, createInvitation(ownerMail), ownerMail)
  await owner.getByRole('button', { name: 'Share calendars' }).first().click()
  await owner.getByRole('dialog').getByLabel('E-mail address').fill(guestMail)
  await owner.getByRole('dialog').getByRole('button', { name: 'Send offer' }).click()
  await expect(owner.getByRole('dialog')).toBeHidden()
  const token = setShareToken(guestMail)

  // The guest is not signed in: the page asks for the sign-in, keeps the token through it and
  // then accepts. The guest has an invitation for the address of the offer.
  const guest = await (await browser.newContext()).newPage()
  const invitation = createInvitation(guestMail)
  await signUp(guest, invitation, guestMail)
  await guest.goto(`/en-US/shares/accept#${token}`)
  await expect(guest.getByRole('heading', { level: 1, name: 'Accept a share' })).toBeVisible()
  await expectAccessible(guest)
  await guest.getByRole('button', { name: 'Accept' }).click()
  await expect(guest).toHaveURL(/\/en-US\/calendars$/)
  await expect(guest.getByRole('region', { name: 'Shared with you' }).getByText('Accepted')).toBeVisible()

  await guest.getByRole('button', { name: 'End share' }).click()
  await guest.getByRole('alertdialog').getByRole('button', { name: 'End share' }).click()
  await guest.getByRole('alertdialog').getByRole('button', { name: 'Remove entry' }).click()
  await expect(guest.getByText('Nothing shared yet')).toBeVisible()
  await owner.reload()
  await owner.getByRole('button', { name: 'Ended', exact: true }).click()
  await expect(owner.getByText(guestMail, { exact: true })).toBeVisible()

  // The token is used. A second try says the link does not work.
  await guest.goto(`/en-US/shares/accept#${token}`)
  await guest.getByRole('button', { name: 'Accept' }).click()
  await expect(guest.getByRole('alert')).toContainText('share link does not work')
})

test('a signed-out person keeps the share link through the sign-in', async ({ browser }) => {
  const ownerMail = uniqueEmail('lender')
  const guestMail = uniqueEmail('borrower')

  const owner = await (await browser.newContext()).newPage()
  await signUp(owner, createInvitation(ownerMail), ownerMail)
  await owner.getByRole('button', { name: 'Share calendars' }).first().click()
  await owner.getByRole('dialog').getByLabel('E-mail address').fill(guestMail)
  await owner.getByRole('dialog').getByRole('button', { name: 'Send offer' }).click()
  await expect(owner.getByRole('dialog')).toBeHidden()
  const token = setShareToken(guestMail)

  const guest = await (await browser.newContext()).newPage()
  await signUp(guest, createInvitation(guestMail), guestMail)
  await guest.getByRole('button', { name: /Account menu/ }).click()
  await guest.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(guest).toHaveURL(/\/en-US\/sign-in$/)

  // The link, opened without a session: the token leaves the address bar, the sign-in goes by
  // Google, and the page of the link is back with the token.
  await guest.goto(`/en-US/shares/accept#${token}`)
  await expect(guest).toHaveURL(/\/en-US\/shares\/accept$/)
  await guest.getByRole('button', { name: 'Sign in with Google' }).click()
  await approveAtGoogle(guest, guestMail)
  await expect(guest).toHaveURL(/\/en-US\/shares\/accept$/)
  await guest.getByRole('button', { name: 'Accept' }).click()
  await expect(guest).toHaveURL(/\/en-US\/calendars$/)
  await expect(guest.getByRole('region', { name: 'Shared with you' }).getByText('Accepted')).toBeVisible()
})

test('every page links the imprint and the privacy policy, and the browser holds one cookie', async ({
  page,
}) => {
  const email = uniqueEmail('privacy')
  const origins = new Set<string>()
  page.on('request', (request) => {
    if (request.url().startsWith('http')) origins.add(new URL(request.url()).origin)
  })

  await page.goto('/en-US/sign-in')
  await expectLegalLinks(page)
  await signUp(page, createInvitation(email), email)
  await expectLegalLinks(page)
  await page.goto('/en-US/settings')
  await expectLegalLinks(page)

  const cookies = await page.context().cookies()
  expect(cookies.map((cookie) => cookie.name)).toEqual(['__Host-calbridge_session'])
  // The app, the API and the stub are the only hosts the browser talked to.
  const allowed = [
    process.env.E2E_APP_URL ?? 'http://localhost:3000',
    process.env.E2E_API_URL ?? 'http://localhost:8080',
    `http://localhost:${process.env.GOOGLE_STUB_PORT ?? '8090'}`,
  ]
  expect([...origins].filter((origin) => !allowed.includes(origin))).toEqual([])
})

test('the calendars page has no horizontal scroll at 360 pixels', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  const email = uniqueEmail('phone')
  await signUp(page, createInvitation(email), email)
  const overflow = await page.evaluate(
    () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
  )
  expect(overflow).toBeLessThanOrEqual(0)
  await expectAccessible(page)
})

async function expectLegalLinks(page: Page): Promise<void> {
  const tag = process.env.E2E_RELEASE_TAG ?? 'v1.2.3'
  const release = page.getByRole('link', { name: `Version ${tag.slice(1)}`, exact: true })
  await expect(release).toHaveAttribute(
    'href',
    `https://github.com/ostendorf-cloud/calbridge/releases/tag/${tag}`,
  )
  await expect(release.getByText(tag, { exact: true })).toBeVisible()
  // At phone width the sidebar is a menu. The links stay in the page, so a link exists once.
  await expect(page.getByRole('link', { name: 'Imprint' }).first()).toHaveAttribute(
    'href',
    `http://localhost:${process.env.LANDING_PORT ?? 3200}/imprint`,
  )
  await expect(page.getByRole('link', { name: 'Privacy' }).first()).toHaveAttribute(
    'href',
    `http://localhost:${process.env.LANDING_PORT ?? 3200}/privacy`,
  )
}

test('an invitation for another address makes no account', async ({ page }) => {
  const invited = uniqueEmail('invited')
  const other = uniqueEmail('other')
  const invitation = createInvitation(invited)

  await page.goto(`${invitation.path}${invitation.hash}`)
  await page.getByRole('button', { name: 'Sign in with Google' }).click()
  await approveAtGoogle(page, other)
  await expect(page).toHaveURL(/\/en-US\/sign-in\?error=invitation_email_mismatch$/)
  await expect(page.getByRole('alert')).toContainText('invitation is for another e-mail address')
  await expectAccessible(page)

  // No account was made for the other address: it is not registered.
  await page.getByRole('button', { name: 'Sign in with Google' }).click()
  await approveAtGoogle(page, other)
  await expect(page).toHaveURL(/\/en-US\/sign-in\?error=not_registered$/)
})

test('the settings keep the name, the language and the color mode, and list the identity', async ({
  page,
}) => {
  const email = uniqueEmail('settings')
  await signUp(page, createInvitation(email), email)
  await page.getByRole('button', { name: /Account menu/ }).click()
  await page.getByRole('menuitem', { name: 'Settings' }).click()
  await expect(page).toHaveURL(/\/en-US\/settings$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Settings' })).toBeVisible()
  await expectAccessible(page)

  await page.getByLabel('Display name').fill('Anna Beispiel')
  await page.getByRole('button', { name: 'Save' }).click()
  await expect(page.getByText('Saved.')).toBeVisible()
  await page.reload()
  await expect(page.getByLabel('Display name')).toHaveValue('Anna Beispiel')

  const methods = page.getByRole('region', { name: 'Sign-in methods' })
  await expect(methods.getByRole('listitem').getByText('Google')).toBeVisible()
  await expect(methods.getByText(email)).toBeVisible()

  await page.getByLabel('Color mode').selectOption('dark')
  await expect(page.locator('html')).toHaveClass(/dark/)
  await page.reload()
  await expect(page.locator('html')).toHaveClass(/dark/)
  await expectAccessible(page)

  await page.getByLabel('Language').selectOption('de-DE')
  await expect(page).toHaveURL(/\/de-DE\/settings$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Einstellungen' })).toBeVisible()
  await expectAccessible(page)
  // The language is part of the account, so it is still German after a reload.
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'Einstellungen' })).toBeVisible()
})

test('a person signs out and signs in again without an invitation', async ({ page }) => {
  const email = uniqueEmail('again')
  await signUp(page, createInvitation(email), email)
  await page.getByRole('button', { name: /Account menu/ }).click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)

  await page.getByRole('button', { name: 'Sign in with Google' }).click()
  await approveAtGoogle(page, email)
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Calendars' })).toBeVisible()
})

test('the end of an identity link shows its message on the settings page', async ({ page }) => {
  const email = uniqueEmail('link')
  await signUp(page, createInvitation(email), email)
  // The API sends the browser here without a locale when a link of an identity ends.
  await page.goto('/settings/identities?error=identity_in_use')
  await expect(page).toHaveURL(/\/en-US\/settings\?error=identity_in_use$/)
  await expect(page.getByRole('alert')).toContainText('belongs to another account')
  await expectAccessible(page)
})

test('a new account sees the empty state of the connected calendars, with a connect link and a button for iCloud', async ({
  page,
}) => {
  const email = uniqueEmail('grants')
  await signUp(page, createInvitation(email), email)
  // The stack has the Microsoft stub as its only OAuth provider, so the page offers its link, and
  // iCloud has a button because it needs no setup on the server.
  const section = page.getByRole('region', { name: 'Connected calendars' })
  await expect(section.getByRole('heading', { name: 'No calendar account connected' })).toBeVisible()
  await expect(section.getByRole('link')).toHaveText(['Connect Microsoft 365'])
  await expect(section.getByRole('button', { name: 'Connect iCloud' })).toBeVisible()
  await expectAccessible(page)

  await page.goto('/de-DE/calendars')
  const german = page.getByRole('region', { name: 'Verbundene Kalender' })
  await expect(german.getByRole('heading', { name: 'Kein Kalenderkonto verbunden' })).toBeVisible()
  await expectAccessible(page)
})

test('the end of a connect shows its result once and leaves the address clean', async ({ page }) => {
  const email = uniqueEmail('connect')
  await signUp(page, createInvitation(email), email)
  // The API sends the browser here without a locale when a connect ends.
  await page.goto('/calendars?connect_error=provider_unavailable')
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
  await expect(page.getByText('did not list the calendars of the account')).toBeVisible()

  await page.goto('/calendars?connected=microsoft')
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
  await expect(page.getByText('The Microsoft 365 account is connected.')).toBeVisible()
  await page.reload()
  await expect(page.getByText('The Microsoft 365 account is connected.')).toHaveCount(0)
})

test('a connect without the permission to read keeps its message until a reload', async ({ page }) => {
  const email = uniqueEmail('no-read')
  await signUp(page, createInvitation(email), email)
  await page.goto('/calendars?connect_error=microsoft_calendar_read_required')
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
  await expect(page.getByRole('alert')).toContainText('approve the access to your calendars at Microsoft')
  await expect(page.getByRole('alert').getByRole('link', { name: 'Connect again' })).toHaveAttribute(
    'href',
    /\/v1\/connect\/microsoft\/start$/,
  )
  await expectAccessible(page)
  await page.reload()
  await expect(page.getByRole('heading', { name: 'No calendar account connected' })).toBeVisible()
  await expect(page.getByRole('alert')).toHaveCount(0)

  // This stack has no Google client, so there is nothing to retry.
  await page.goto('/de-DE/calendars?connect_error=google_calendar_read_required')
  await expect(page).toHaveURL(/\/de-DE\/calendars$/)
  await expect(page.getByRole('alert')).toContainText('Das Google-Konto wurde nicht verbunden')
  await expect(page.getByRole('link', { name: 'Microsoft 365 verbinden' })).toBeVisible()
  await expect(page.getByRole('alert').getByRole('link')).toHaveCount(0)
})

test('a Microsoft 365 account is connected, a calendar is turned on and the account is removed', async ({
  page,
}) => {
  const owner = uniqueEmail('owner')
  const email = uniqueEmail('microsoft')
  await signUp(page, createInvitation(owner), owner)
  await page.getByRole('link', { name: 'Connect Microsoft 365' }).click()
  await approveAtMicrosoft(page, email)

  // The API ends the connect on the calendars page and the page takes the result out of the address.
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
  await expect(page.getByText('The Microsoft 365 account is connected.')).toBeVisible()
  const section = page.getByRole('region', { name: 'Connected calendars' })
  await expect(section.getByText(email, { exact: true })).toBeVisible()
  const calendars = section.getByRole('list', { name: `Calendars of ${email}` })
  await expect(calendars.getByText('Calendar', { exact: true })).toBeVisible()
  await expect(calendars.getByText('Holidays', { exact: true })).toBeVisible()
  await expectAccessible(page)

  // The default calendar is read from the start. Another one is off until the person turns it on.
  await expect(section.getByRole('switch', { name: 'Read Calendar' })).toBeChecked()
  const holidays = section.getByRole('switch', { name: 'Read Holidays' })
  await expect(holidays).not.toBeChecked()
  await holidays.click()
  await expect(holidays).toBeChecked()
  await page.reload()
  await expect(
    page.getByRole('region', { name: 'Connected calendars' }).getByRole('switch', { name: 'Read Holidays' }),
  ).toBeChecked()

  await page.getByRole('button', { name: `Remove ${email}` }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove account' }).click()
  await expect(page.getByText('The account is removed.')).toBeVisible()
  await expect(
    page
      .getByRole('region', { name: 'Connected calendars' })
      .getByRole('heading', { name: 'No calendar account connected' }),
  ).toBeVisible()
  await expectAccessible(page)
})

test('a connection copies an event, and a delete can keep the copy', async ({ page }) => {
  // The worker passes the connection once in each sync interval, one minute in this stack.
  test.setTimeout(240_000)
  const owner = uniqueEmail('owner')
  const email = uniqueEmail('microsoft')
  await signUp(page, createInvitation(owner), owner)
  await page.getByRole('link', { name: 'Connect Microsoft 365' }).click()
  await approveAtMicrosoft(page, email)
  await expect(page.getByText('The Microsoft 365 account is connected.')).toBeVisible()
  await putStubEvent(email, 'holidays', 'Public holiday')

  await page.getByRole('link', { name: 'Connections' }).click()
  await page.getByRole('button', { name: 'New connection' }).click()
  const sheet = page.getByRole('dialog', { name: 'New connection' })
  await sheet.getByLabel('Source calendar').selectOption({ label: `Holidays (${email})` })
  await sheet.getByLabel('Target calendar').selectOption({ label: `Calendar (${email})` })
  await sheet.getByLabel('Level', { exact: true }).selectOption('title')
  await sheet.getByRole('button', { name: 'Create connection' }).click()
  await expect
    .poll(() => stubSubjects(email, 'calendar'), { timeout: 180_000, intervals: [2000] })
    .toEqual(['Public holiday'])

  const panel = page.getByRole('dialog', { name: 'Connection' })
  await panel.getByRole('button', { name: 'Delete' }).click()
  const ask = page.getByRole('alertdialog', { name: 'Delete this connection?' })
  await ask.getByRole('radio', { name: 'Keep the copies' }).check()
  await ask.getByRole('button', { name: 'Delete connection' }).click()
  // The connection is ending until the next pass of the worker removes it.
  await expect(panel).toBeHidden({ timeout: 180_000 })
  expect(await stubSubjects(email, 'calendar')).toEqual(['Public holiday'])
})

test('an old path says the page does not exist for a signed-in person', async ({ page }) => {
  const email = uniqueEmail('old-path')
  await signUp(page, createInvitation(email), email)
  // No redirect of old paths: the static server answers with the shell, and the app says so.
  await page.goto('/invite/some-token')
  await expect(page.getByRole('heading', { level: 1, name: 'Page not found' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Try again' })).toHaveCount(0)
  await expectAccessible(page)
  await page.getByRole('link', { name: 'Go to the start' }).click()
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
})
