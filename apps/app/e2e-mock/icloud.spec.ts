// SPDX-License-Identifier: Elastic-2.0

import { expect, test } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'

// The iCloud connect, the replace of a password and the read interval against the mock API.

const calendars = '/en-US/calendars'

test.beforeEach(async ({ request }) => {
  const response = await request.post('/__mock/reset')
  expect(response.ok()).toBe(true)
})

const dialog = (page: import('@playwright/test').Page) => page.getByRole('dialog')
const account = (page: import('@playwright/test').Page, email: string) =>
  page.getByRole('listitem').filter({ hasText: email }).first()

test('connects an iCloud account, and a rejected password shows the message and empties the field', async ({
  page,
}) => {
  await page.goto(calendars)
  await page.getByRole('button', { name: 'Connect iCloud' }).first().click()
  const form = dialog(page)
  await expect(form).toBeVisible()
  await expectAccessible(page)

  await form.getByLabel('Apple ID').fill('bea@icloud.example')
  await form.getByLabel('App-specific password').fill('wrong-password')
  await form.getByRole('button', { name: 'Connect', exact: true }).click()
  await expect(form.getByRole('alert')).toContainText('iCloud did not accept')
  await expect(form.getByLabel('Apple ID')).toHaveValue('bea@icloud.example')
  await expect(form.getByLabel('App-specific password')).toHaveValue('')

  await form.getByLabel('App-specific password').fill('abcd-efgh-ijkl-mnop')
  await form.getByLabel('Read every').selectOption('3600')
  await form.getByRole('button', { name: 'Connect', exact: true }).click()
  await expect(form).toBeHidden()
  await expect(page.getByText('The iCloud account is connected.')).toBeVisible()
  await expect(account(page, 'bea@icloud.example')).toContainText('Connected')
  await expect(account(page, 'bea@icloud.example').getByLabel('Read every')).toHaveValue('3600')
})

test('replaces the password of an account that needs attention', async ({ page }) => {
  await page.goto(calendars)
  const row = account(page, 'anna@icloud.example')
  await expect(row).toContainText('iCloud no longer accepts the app-specific password')
  await expect(row).toContainText('Needs attention')
  await row.getByRole('button', { name: 'Replace password' }).click()
  const form = dialog(page)
  await expect(form.getByLabel('Apple ID')).toHaveValue('anna@icloud.example')
  await expect(form.getByLabel('Apple ID')).toHaveAttribute('readonly', '')
  await expect(form.getByLabel('Read every')).toHaveCount(0)
  await form.getByLabel('App-specific password').fill('abcd-efgh-ijkl-mnop')
  await form.getByRole('button', { name: 'Replace password' }).click()
  await expect(form).toBeHidden()
  await expect(account(page, 'anna@icloud.example')).toContainText('Connected')
  await expect(
    account(page, 'anna@icloud.example').getByRole('button', { name: 'Replace password' }),
  ).toHaveCount(0)
})

test('changes the read interval and keeps it after a reload', async ({ page }) => {
  await page.goto(calendars)
  const select = account(page, 'anna@work.example').getByLabel('Read every')
  await expect(select).toHaveValue('900')
  await select.selectOption('21600')
  await expect(page.getByText('calbridge now reads anna@work.example every 6 hours.')).toBeVisible()
  await page.reload()
  await expect(account(page, 'anna@work.example').getByLabel('Read every')).toHaveValue('21600')
  // An account without an interval of its own shows the one of the server.
  await expect(account(page, 'anna@example.org').getByLabel('Read every')).toHaveValue('')
})

test('the dialog fits a phone and has no accessibility violation', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  await page.goto(calendars)
  await page.getByRole('button', { name: 'Connect iCloud' }).first().click()
  await expect(dialog(page)).toBeVisible()
  expect(
    await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth),
  ).toBe(false)
  await expectAccessible(page)
})
