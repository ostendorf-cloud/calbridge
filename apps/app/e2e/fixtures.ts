// SPDX-License-Identifier: Elastic-2.0

import AxeBuilder from '@axe-core/playwright'
import { expect, type Page } from '@playwright/test'

/** The page has no accessibility violation of the levels WCAG 2.1 A and AA, 2.2 AA included. */
export async function expectAccessible(page: Page): Promise<void> {
  // A color in the middle of a transition has no meaning for the contrast check. An animation that is
  // canceled in the meantime, such as a toast that leaves, rejects `finished` and is over as well.
  await page.evaluate(() =>
    Promise.all(document.getAnimations().map((animation) => animation.finished.catch(() => undefined))),
  )
  const result = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
    .analyze()
  expect(result.violations.map((v) => `${v.id}: ${v.help}`)).toEqual([])
}

// The heading and profile field can appear while the panel still has disabled, fading buttons.
// Wait for the account request to finish before expectAccessible waits for the transitions.
export async function expectSettingsAccessible(page: Page, deletionLabel = 'Delete account') {
  const deletion = page.getByRole('button', { name: new RegExp('^' + deletionLabel) })
  await expect(deletion).toBeEnabled()
  await expect(deletion).toHaveCSS('opacity', '1')
  const profile = page.getByRole('button', {
    name: deletionLabel === 'Delete account' ? 'Edit profile' : 'Profil bearbeiten',
    exact: true,
  })
  await expect(profile).toBeEnabled()
  await expect(profile).toHaveCSS('opacity', '1')
  await expectAccessible(page)
}

export const testPassword = 'calendar browser fixture'
export async function credentials(page: Page, email: string, action = 'Sign in') {
  if (action !== 'Sign in') await page.getByRole('button', { name: action, exact: true }).click()
  const form = page.locator('form').filter({ has: page.locator('input[type=password]') })
  await form.getByLabel('Email address').fill(email)
  await form.locator('input[type=password]').fill(testPassword)
  await form.getByRole('button', { name: action, exact: true }).click()
}

export async function confirmInvitation(page: Page, email: string) {
  const mailbox = 'http://127.0.0.1:' + process.env.MAIL_PORT + '/api/v1'
  await page.getByRole('button', { name: 'Request confirmation' }).click()
  let proof = ''
  await expect
    .poll(async () => {
      const response = await page.request.get(mailbox + '/messages')
      const { messages } = (await response.json()) as {
        messages: { ID: string; To: { Address: string }[] }[]
      }
      const message = messages.find((m) => m.To.some((to) => to.Address === email))
      if (!message) return false
      const body = await page.request.get(mailbox + '/message/' + message.ID)
      const { Text } = (await body.json()) as { Text: string }
      proof = Text.match(/#confirmation=([A-Za-z0-9_-]{43})/)?.[1] ?? ''
      return Boolean(proof)
    })
    .toBe(true)
  await page.getByLabel('Confirmation code').fill(proof)
  await page.getByRole('button', { name: 'Apply', exact: true }).click()
  await expect(page.getByLabel('Confirmation code')).toBeHidden()
}

/** Signs in on the page of the Microsoft stub with an e-mail address. A link of the app starts it. */
export async function approveAtMicrosoft(page: Page, email: string): Promise<void> {
  await page.waitForURL(/\/oauth2\/v2\.0\/authorize/)
  await page.getByLabel('E-mail address').fill(email)
  await page.getByRole('button', { name: 'Sign in' }).click()
}

/** Makes an account through an invitation and ends on the page of the calendars. */
export async function signUp(
  page: Page,
  invite: { path: string; hash: string },
  email: string,
): Promise<void> {
  await page.goto(`${invite.path}${invite.hash}`)
  await confirmInvitation(page, email)
  await credentials(page, email, 'Create account')
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
}

let counter = 0
/** An address no other test uses. */
export function uniqueEmail(prefix: string): string {
  counter += 1
  return `${prefix}-${Date.now().toString(36)}-${counter}@example.org`
}
