// SPDX-License-Identifier: Elastic-2.0

import { expect, test, type Page } from '@playwright/test'
import { approveAtGoogle, expectAccessible, signUp, uniqueEmail } from './fixtures'
import { createInvitation, setShareToken } from './stack'

test('the root and the unprefixed paths go to the language of the person', async ({ page }) => {
  await page.goto('/')
  await expect(page).toHaveURL(/\/en-US\/sign-in$/)
  await expect(page.getByRole('heading', { level: 1, name: 'Sign in' })).toBeVisible()
  await expectAccessible(page)

  // The old path of an invitation is not redirected: it answers 404.
  const response = await page.goto('/invite/some-token')
  expect(response?.status()).toBe(404)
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
  const toggle = page.getByRole('button', { name: /Color mode/ })
  const html = page.locator('html')
  await toggle.click()
  await expect(html).toHaveClass(/light/)
  await expectAccessible(page)
  await toggle.click()
  await expect(html).toHaveClass(/dark/)
  await expectAccessible(page)
})

test('an address without an invitation cannot sign in', async ({ page }) => {
  await page.goto('/en-US/sign-in')
  await page.getByRole('button', { name: 'Sign in with Google' }).click()
  await approveAtGoogle(page, uniqueEmail('stranger'))
  await expect(page).toHaveURL(/\/en-US\/sign-in\?error=not_registered$/)
  await expect(page.getByRole('alert')).toContainText('no calbridge account yet')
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
  await page.getByRole('alertdialog').getByRole('button', { name: 'End share' }).click()
  await expect(offered.getByText('Ended')).toBeVisible()
  await expect(offered.getByRole('button', { name: 'Withdraw offer' })).toHaveCount(0)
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
  // At phone width the sidebar is a menu. The links stay in the page, so a link exists once.
  await expect(page.getByRole('link', { name: 'Imprint' }).first()).toHaveAttribute(
    'href',
    'https://simon-ostendorf.de/imprint',
  )
  await expect(page.getByRole('link', { name: 'Privacy' }).first()).toHaveAttribute(
    'href',
    'https://simon-ostendorf.de/privacy',
  )
}
