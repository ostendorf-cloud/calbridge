// SPDX-License-Identifier: Elastic-2.0

import { randomBytes } from 'node:crypto'
import { expect, test, type Page } from '@playwright/test'
import {
  credentials,
  deletionMail,
  mailTokens,
  signInByMail,
  waitForMail,
  testPassword,
  confirmInvitation,
  approveAtMicrosoft,
  expectAccessible,
  expectSettingsAccessible,
  signUp,
  uniqueEmail,
} from './fixtures'
import {
  accountRows,
  ageSignIn,
  authorizeProvider,
  createInvitation,
  putStubEvent,
  stubSubjects,
  setShareToken,
} from './stack'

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
  await page.getByRole('button', { name: 'Language: English', exact: true }).click()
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
  await credentials(page, uniqueEmail('stranger'))
  await expect(page.getByRole('status').filter({ hasText: 'Check your sign-in details.' })).toHaveText(
    'Check your sign-in details.',
  )
  await expectAccessible(page)
})

test('an invitation makes an account, sign out ends the session', async ({ page }) => {
  const email = uniqueEmail('anna')
  await signUp(page, createInvitation(email), email)
  await expect(page.getByRole('heading', { level: 1, name: 'Calendars' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'No calendar account connected' })).toBeVisible()
  await expectAccessible(page)
  await page.getByRole('link', { name: 'Shares', exact: true }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Shares' })).toBeVisible()
  await expect(page.getByText('Nothing shared yet')).toBeVisible()
  await expectAccessible(page)
  await page.getByRole('link', { name: 'Calendars', exact: true }).click()
  // A reload before the page has changed would load the shares again.
  await expect(page.getByRole('heading', { level: 1, name: 'Calendars' })).toBeVisible()

  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'Calendars' })).toBeVisible()

  await page.locator('[data-slot=sidebar-footer] button[aria-haspopup=menu]').click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)
  await page.goto('/en-US/calendars')
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)
})

test('a person downloads their data and ends the session on a phone', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  const email = uniqueEmail('export')
  await signUp(page, createInvitation(email), email)
  await page.goto('/en-US/account?panel=export')
  await expect(page.getByRole('dialog').getByRole('link')).toHaveAttribute('href', '/v1/me/export')
  await page.keyboard.press('Escape')
  const response = await page.request.get('/v1/me/export')
  expect(response.ok()).toBe(true)
  expect(await response.json()).toMatchObject({ version: 4, account: { email } })
  await page.getByRole('button', { name: 'Show or hide the sidebar' }).click()
  await page.locator('[data-slot=sidebar-footer] button[aria-haspopup=menu]').click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/sign-in$/)
  expect((await page.request.get('/v1/me/export')).status()).toBe(401)
})

test('an invitation link without a token says so', async ({ page }) => {
  await page.goto('/en-US/invite')
  await expect(page.getByRole('alert')).toContainText('Invalid invitation')
  await expectAccessible(page)
})

test('a person offers a share, changes its level and ends it', async ({ page }) => {
  const email = uniqueEmail('owner')
  const guest = uniqueEmail('guest')
  await signUp(page, createInvitation(email), email)

  await page.goto('/en-US/shares')
  await page.getByRole('button', { name: 'Share calendars' }).first().click()
  const dialog = page.getByRole('dialog')
  await expectAccessible(page)
  await dialog.getByLabel('Email address').fill(guest)
  await dialog.getByRole('button', { name: 'Send offer' }).click()
  await expect(dialog).toBeHidden()

  const offered = page.getByRole('region', { name: 'Shared by you' })
  await expect(offered.getByText('Waiting for an answer')).toBeVisible()
  await expectAccessible(page)
  await offered.getByRole('button', { name: `Open the shares with ${guest}` }).click()
  const panel = page.getByRole('dialog', { name: guest })
  await expect(panel.getByText('Open', { exact: true })).toBeVisible()
  await panel.getByRole('combobox', { name: 'Change the level' }).selectOption('details')
  // The open panel hides the page behind it from the roles, so the region is not found by its role.
  await expect(page.locator('[data-tile]').getByText('Details')).toBeVisible()
  await expectAccessible(page)

  await panel.getByRole('button', { name: 'Withdraw' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Withdraw' }).click()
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
  await owner.goto('/en-US/shares')
  await owner.getByRole('button', { name: 'Share calendars' }).first().click()
  await owner.getByRole('dialog').getByLabel('Email address').fill(guestMail)
  await owner.getByRole('dialog').getByRole('button', { name: 'Send offer' }).click()
  await expect(owner.getByRole('dialog')).toBeHidden()
  const token = setShareToken(guestMail)

  // The guest is not signed in: the page asks for the sign-in, keeps the token through it and
  // then accepts. The guest has an invitation for the address of the offer.
  const guest = await (await browser.newContext()).newPage()
  const invitation = createInvitation(guestMail)
  await signUp(guest, invitation, guestMail)
  await guest.goto(`/shares/accept/#${token}`)
  await expect(guest.getByRole('heading', { level: 1, name: 'Accept a share' })).toBeVisible()
  await expectAccessible(guest)
  await guest.getByRole('button', { name: 'Accept' }).click()
  await expect(guest).toHaveURL(/\/en-US\/shares$/)
  const received = guest.getByRole('region', { name: 'Shared with you' })
  await expect(received.getByText('Waiting for the other person')).toBeVisible()

  await received.getByRole('button', { name: /^Open the shares with/ }).click()
  const panel = guest.getByRole('dialog')
  await expect(panel.getByText('Accepted', { exact: true })).toBeVisible()
  await panel.getByRole('button', { name: 'End share' }).click()
  await guest.getByRole('alertdialog').getByRole('button', { name: 'End share' }).click()
  await guest.getByRole('alertdialog').getByRole('button', { name: 'Remove entry' }).click()
  await expect(guest.getByText('Nothing shared yet')).toBeVisible()
  await owner.reload()
  await owner.getByRole('button', { name: 'Ended', exact: true }).click()
  await expect(owner.getByText(guestMail, { exact: true })).toBeVisible()

  // The token is used. A second try says the link does not work.
  await guest.goto(`/shares/accept#${token}`)
  await guest.getByRole('button', { name: 'Accept' }).click()
  await expect(guest.getByRole('alert')).toContainText('share link does not work')
})

test('a signed-out person keeps the share link through the sign-in', async ({ browser }) => {
  const ownerMail = uniqueEmail('lender')
  const guestMail = uniqueEmail('borrower')

  const owner = await (await browser.newContext()).newPage()
  await signUp(owner, createInvitation(ownerMail), ownerMail)
  await owner.goto('/en-US/shares')
  await owner.getByRole('button', { name: 'Share calendars' }).first().click()
  await owner.getByRole('dialog').getByLabel('Email address').fill(guestMail)
  await owner.getByRole('dialog').getByRole('button', { name: 'Send offer' }).click()
  await expect(owner.getByRole('dialog')).toBeHidden()
  const token = setShareToken(guestMail)

  const guest = await (await browser.newContext()).newPage()
  await signUp(guest, createInvitation(guestMail), guestMail)
  await guest.locator('[data-slot=sidebar-footer] button[aria-haspopup=menu]').click()
  await guest.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(guest).toHaveURL(/\/en-US\/sign-in$/)

  // The link, opened without a session: the token leaves the address bar, the person signs in, and the page of the link is back with the token.
  await guest.goto(`/shares/accept#${token}`)
  await expect(guest).toHaveURL(/\/en-US\/shares\/accept$/)
  await guest.getByRole('button', { name: 'Sign in', exact: true }).click()
  await credentials(guest, guestMail)
  await expect(guest).toHaveURL(/\/en-US\/shares\/accept$/)
  await guest.getByRole('button', { name: 'Accept' }).click()
  await expect(guest).toHaveURL(/\/en-US\/shares$/)
  const received = guest.getByRole('region', { name: 'Shared with you' })
  await expect(received.getByText('Waiting for the other person')).toBeVisible()
})

test('every page links the imprint and the privacy policy, and the browser holds the session and its proof', async ({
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
  expect(cookies.map((cookie) => cookie.name).sort()).toEqual([
    '__Host-calbridge_csrf',
    '__Host-calbridge_session',
  ])
  // The app, the API and the stub are the only hosts the browser talked to.
  const allowed = [
    process.env.E2E_APP_URL ?? 'http://localhost:3000',
    process.env.E2E_API_URL ?? 'http://localhost:8080',
    process.env.OIDC_STUB_ISSUER ?? '',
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
  await confirmInvitation(page, invited)
  await credentials(page, other, 'Create account')
  await expect(page.getByText('Use the invited address.').first()).toBeVisible()
  expect((await page.request.get('/v1/me')).status()).toBe(401)
})

test('the account keeps the name, language and color mode and shows the address', async ({ page }) => {
  const email = uniqueEmail('settings')
  await signUp(page, createInvitation(email), email)
  await page.locator('[data-slot=sidebar-footer] button[aria-haspopup=menu]').click()
  await page.getByRole('menuitem', { name: 'Your account' }).click()
  await expect(page).toHaveURL(/\/en-US\/account$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Your account' })).toBeVisible()
  await expectSettingsAccessible(page)
  await page.getByRole('button', { name: 'Edit profile' }).click()

  await page.getByLabel('Display name').fill('Anna Beispiel')
  await page.getByRole('button', { name: 'Save name' }).click()
  await expect(page.getByText('Saved', { exact: true }).first()).toBeVisible()
  await page.reload()
  await expect(page.getByLabel('Display name')).toHaveValue('Anna Beispiel')

  await page.keyboard.press('Escape')
  await expect(page.getByText(email, { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Dark', exact: true }).click()
  await expect(page.locator('html')).toHaveClass(/dark/)
  await page.reload()
  await expect(page.locator('html')).toHaveClass(/dark/)
  await expectSettingsAccessible(page)

  await page.getByRole('button', { name: /Language.*English/ }).click()
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click()
  await expect(page).toHaveURL(/\/de-DE\/account$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Dein Konto' })).toBeVisible()
  await expectSettingsAccessible(page, 'Konto löschen')
  // The language is part of the account, so it is still German after a reload.
  await page.reload()
  await expect(page.getByRole('heading', { level: 1, name: 'Dein Konto' })).toBeVisible()
})

test('a person signs out and signs in again without an invitation', async ({ page }) => {
  const email = uniqueEmail('again')
  await signUp(page, createInvitation(email), email)
  await page.locator('[data-slot=sidebar-footer] button[aria-haspopup=menu]').click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)

  await credentials(page, email)
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Calendars' })).toBeVisible()
})

test('a provider return crosses the static redirect once and keeps the session', async ({ page }) => {
  const email = uniqueEmail('provider')
  await signUp(page, createInvitation(email), email)
  const me = await (await page.request.get('/v1/me')).json()
  authorizeProvider(email, me.id)
  await page.locator('[data-slot=sidebar-footer] button[aria-haspopup=menu]').click()
  await page.getByRole('menuitem', { name: 'Sign out' }).click()
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)
  const returns: number[] = []
  let starts = 0
  let redemptions = 0
  page.on('response', (response) => {
    const path = new URL(response.url()).pathname
    if (path === '/account/return' || path === '/account/return/') returns.push(response.status())
    if (path === '/auth/v1/sessions/oidc/start') starts++
    if (path === '/auth/v1/oidc/results') redemptions++
  })
  await page.getByRole('button', { name: /Test provider/ }).click()
  await page.waitForURL(/\/authorize\?/)
  expect(new URL(page.url()).searchParams.get('redirect_uri')).toBe(
    process.env.E2E_APP_URL + '/auth/v1/oidc/oidc/callback',
  )
  await page.getByLabel('E-mail address').fill(email)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
  await page.reload()
  await expect(page.getByRole('heading', { name: 'Calendars', exact: true })).toBeVisible()
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
  expect((await (await page.request.get('/v1/me')).json()).id).toBe(me.id)
  expect(returns).toEqual([301, 200])
  expect(starts).toBe(1)
  expect(redemptions).toBe(1)
})

for (const suffix of ['', '/']) {
  for (const path of ['/account/return', '/sign-in/return']) {
    test('missing browser state at ' + path + suffix, async ({ page }) => {
      await page.goto(path + suffix)
      await expect(page.getByText('Start sign-in again.')).toBeVisible()
      await expect(page.getByRole('button', { name: 'Try again' })).toBeVisible()
      expect((await page.request.get('/v1/me')).status()).toBe(401)
    })
  }
  test('invitation at /invite' + suffix, async ({ page }) => {
    const invite = createInvitation(uniqueEmail('links'))
    await page.goto(invite.path + suffix + invite.hash)
    await expect(page.getByRole('button', { name: 'Request confirmation' })).toBeVisible()
    await expect(page).toHaveURL(/\/en-US\/invite$/)
  })
  for (const [action, label] of Object.entries({
    mailLogin: 'Sign in with this link',
    reset: 'Reset password',
    confirmEmail: 'Confirm email address',
    deletion: 'Delete this account?',
  })) {
    test('mail link at /account-mail' + suffix + ' for ' + action, async ({ page }) => {
      const proof = randomBytes(32).toString('base64url')
      await page.goto('/account-mail' + suffix + '?action=' + action + '&locale=en-US#' + proof)
      await expect(
        page.getByRole(action === 'deletion' ? 'heading' : 'button', { name: label, exact: true }),
      ).toBeVisible()
      expect(new URL(page.url()).hash).toBe('')
      expect(new URL(page.url()).searchParams.get('action')).toBe(action)
    })
  }
}

test('a new account sees the empty state of the connected calendars, with a connect link and a button for iCloud', async ({
  page,
}) => {
  const email = uniqueEmail('grants')
  await signUp(page, createInvitation(email), email)
  // The stack has the Microsoft stub as its only OAuth provider, so the page offers its link, and
  // iCloud has a button because it needs no setup on the server.
  const section = page.getByRole('region', { name: 'Connected', exact: true })
  await expect(section.getByRole('heading', { name: 'No calendar account connected' })).toBeVisible()
  await expect(section.getByRole('link')).toHaveCount(0)
  const add = page.getByRole('region', { name: 'Add', exact: true })
  await expect(add.getByRole('link')).toHaveText(['Connect Microsoft'])
  await expect(add.getByRole('button', { name: 'Connect iCloud' })).toBeVisible()
  await expectAccessible(page)

  await page.goto('/de-DE/calendars')
  const german = page.getByRole('region', { name: 'Verbunden', exact: true })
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
  await expect(page.getByRole('link', { name: 'Microsoft verbinden' })).toBeVisible()
  await expect(page.getByRole('alert').getByRole('link')).toHaveCount(0)
})

test('a Microsoft 365 account is connected, a calendar is turned on and the account is removed', async ({
  page,
}) => {
  const owner = uniqueEmail('owner')
  const email = uniqueEmail('microsoft')
  await signUp(page, createInvitation(owner), owner)
  await page.getByRole('link', { name: 'Connect Microsoft' }).click()
  await approveAtMicrosoft(page, email)

  // The API ends the connect on the calendars page and the page takes the result out of the address.
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
  await expect(page.getByText('The Microsoft 365 account is connected.')).toBeVisible()
  const section = page.getByRole('region', { name: 'Connected', exact: true })
  await expect(section.getByText(email, { exact: true })).toBeVisible()
  await expectAccessible(page)
  await section.getByRole('button', { name: `Open ${email}` }).click()
  const panel = page.getByRole('dialog', { name: email })
  const calendars = panel.getByRole('list', { name: `Calendars of ${email}` })
  await expect(calendars.getByText('Calendar', { exact: true })).toBeVisible()
  await expect(calendars.getByText('Holidays', { exact: true })).toBeVisible()
  await expectAccessible(page)

  // The default calendar is read from the start. Another one is off until the person turns it on.
  await expect(panel.getByRole('switch', { name: 'Read Calendar' })).toBeChecked()
  const holidays = panel.getByRole('switch', { name: 'Read Holidays' })
  await expect(holidays).not.toBeChecked()
  await holidays.click()
  await expect(holidays).toBeChecked()
  await page.reload()
  await expect(holidays).toBeChecked()

  await panel.getByRole('button', { name: 'More', exact: true }).click()
  await page.getByRole('menuitem', { name: 'Remove account' }).click()
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove account' }).click()
  await expect(page.getByText('The account is removed.')).toBeVisible()
  await expect(panel).toBeHidden()
  await expect(section.getByRole('heading', { name: 'No calendar account connected' })).toBeVisible()
  await expectAccessible(page)
})

test('a connection copies an event, and a delete can keep the copy', async ({ page }) => {
  // The worker passes the connection once in each sync interval, one minute in this stack.
  test.setTimeout(240_000)
  const owner = uniqueEmail('owner')
  const email = uniqueEmail('microsoft')
  await signUp(page, createInvitation(owner), owner)
  await page.getByRole('link', { name: 'Connect Microsoft' }).click()
  await approveAtMicrosoft(page, email)
  await expect(page.getByText('The Microsoft 365 account is connected.')).toBeVisible()
  await putStubEvent(email, 'holidays', 'Public holiday')

  await page.getByRole('link', { name: 'Connections' }).click()
  await page.getByRole('button', { name: 'New connection' }).click()
  const sheet = page.getByRole('dialog', { name: 'New connection' })
  await sheet.getByLabel('Source calendar').selectOption({ label: `Holidays (${email})` })
  await sheet.getByLabel('Target calendar').selectOption({ label: `Calendar (${email})` })
  await sheet.getByRole('radio', { name: 'Title', exact: true }).check()
  await sheet.getByRole('button', { name: 'Create connection' }).click()
  await expect
    .poll(() => stubSubjects(email, 'calendar'), { timeout: 180_000, intervals: [2000] })
    .toEqual(['Public holiday'])

  const panel = page.getByRole('dialog', { name: 'Holidays to Calendar' })
  await panel.getByRole('button', { name: 'More', exact: true }).click()
  await page.getByRole('menuitem', { name: 'Delete' }).click()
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

/** Opens the deletion of the own account, presses "Send link" and returns the bodies of all requests for it. */
async function requestDeletion(page: Page) {
  const bodies: unknown[] = []
  page.on('request', (request) => {
    if (request.method() === 'POST' && request.url().endsWith('/accounts/current/deletion'))
      bodies.push(request.postDataJSON())
  })
  await page.goto('/en-US/account?panel=delete')
  await page.getByRole('button', { name: 'Delete account', exact: true }).click()
  await page.getByRole('button', { name: 'Send link', exact: true }).click()
  return bodies
}

/** Makes an account that only signs in by email link and returns its ID and the used token. */
async function mailOnlyAccount(page: Page, email: string) {
  const invite = createInvitation(email)
  await page.goto(invite.path + invite.hash)
  const token = await signInByMail(page, email)
  const own = '/auth/v1/accounts/current/'
  const methods = await (await page.request.get(own + 'sign-in-methods')).json()
  expect(methods).toMatchObject({ password_set: false, identities: { items: [] } })
  expect(await (await page.request.get(own + 'passkeys')).json()).toMatchObject({ items: [] })
  const { id } = (await (await page.request.get('/v1/me')).json()) as { id: string }
  return { id, token }
}

test('confirming deletion ends the session and prevents another login', async ({ page }) => {
  const email = uniqueEmail('deletion')
  await signUp(page, createInvitation(email), email)
  const bodies = await requestDeletion(page)
  const dialog = page.getByRole('dialog', { name: "Confirm that it's you" })
  const confirm = dialog.getByRole('button', { name: 'Confirm with password' })
  await confirm.click()
  // Without a password nothing is sent, and a wrong one starts no deletion.
  await confirm.click()
  expect(bodies).toEqual([])
  await dialog.locator('input[type=password]').fill('not the password')
  await confirm.click()
  await expect(dialog.getByRole('status')).toHaveText('Check your sign-in details.')
  await expect(page.getByRole('button', { name: 'Withdraw request' })).toHaveCount(0)
  await dialog.locator('input[type=password]').fill(testPassword)
  await confirm.click()
  await expect(page.getByRole('button', { name: 'Withdraw request' })).toBeVisible()
  await page.goto('/account-deletion#' + (await waitForMail(page, email, deletionMail)))
  await page.getByRole('button', { name: 'Delete account for good' }).click()
  await expect.poll(async () => (await page.request.get('/v1/me')).status()).toBe(401)
  await page.goto('/en-US/sign-in')
  await credentials(page, email)
  await expect(page.getByRole('status').filter({ hasText: 'Check your sign-in details.' })).toHaveText(
    'Check your sign-in details.',
  )
})

test('a person without a password deletes the account after a recent sign-in', async ({ page }) => {
  // The worker erases the account on one of its next passes, one minute apart in this stack.
  test.setTimeout(240_000)
  const email = uniqueEmail('mail-only')
  const { id } = await mailOnlyAccount(page, email)
  const bodies = await requestDeletion(page)
  await expect(page.getByRole('button', { name: 'Withdraw request' })).toBeVisible()
  expect(bodies).toEqual([{}])
  await page.goto('/account-deletion#' + (await waitForMail(page, email, deletionMail)))
  const confirm = page.getByRole('button', { name: 'Delete account for good' })
  await expect(confirm).toBeEnabled()
  expect((await page.request.get('/v1/me')).status()).toBe(200)
  expect(accountRows(id).account).toBe(true)
  await confirm.click()
  await expect.poll(async () => (await page.request.get('/v1/me')).status()).toBe(401)
  await expect.poll(() => accountRows(id).account, { timeout: 180_000, intervals: [2000] }).toBe(false)
})

test('an old sign-in asks for a new one and never repeats the deletion', async ({ page }) => {
  const email = uniqueEmail('stale')
  const { id, token } = await mailOnlyAccount(page, email)
  ageSignIn(id)
  const refusal = page.waitForResponse(
    (response) =>
      response.request().method() === 'POST' && response.url().endsWith('/accounts/current/deletion'),
  )
  const bodies = await requestDeletion(page)
  const refused = await refusal
  expect(refused.status()).toBe(403)
  expect(await refused.json()).toMatchObject({ code: 'fresh_authentication_required' })
  const dialog = page.getByRole('dialog', { name: "Confirm that it's you" })
  await expectAccessible(page)
  await dialog.getByRole('button', { name: 'Sign in again', exact: true }).click()
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)
  expect((await page.request.get('/v1/me')).status()).toBe(401)

  await signInByMail(page, email, [token])
  const me = (await (await page.request.get('/v1/me')).json()) as { id: string }
  expect(me.id).toBe(id)
  // The second sign-in mail came after the refusal, so a deletion mail would be here as well.
  expect(await mailTokens(page, email, deletionMail)).toEqual([])
  expect(accountRows(id)).toEqual({ account: true, deletion: false })
  expect(bodies).toEqual([{}])
})
