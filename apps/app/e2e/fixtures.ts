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

/** Signs in on the page of the Google stub with an e-mail address. The page of the app starts it. */
export async function approveAtGoogle(page: Page, email: string): Promise<void> {
  await page.waitForURL(/\/authorize/)
  await page.getByLabel('E-mail address').fill(email)
  await page.getByRole('button', { name: 'Sign in' }).click()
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
  await page.getByRole('button', { name: 'Sign in with Google' }).click()
  await approveAtGoogle(page, email)
  await expect(page).toHaveURL(/\/en-US\/calendars$/)
}

let counter = 0
/** An address no other test uses. */
export function uniqueEmail(prefix: string): string {
  counter += 1
  return `${prefix}-${Date.now().toString(36)}-${counter}@example.org`
}
