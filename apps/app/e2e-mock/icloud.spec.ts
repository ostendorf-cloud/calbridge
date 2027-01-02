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
  page.locator('[data-tile]').filter({ hasText: email })
/** Opens the panel of an account from its tile. */
async function openAccount(page: import('@playwright/test').Page, email: string) {
  await page.getByRole('button', { name: `Open ${email}`, exact: true }).click()
  return page.getByRole('dialog', { name: email })
}
const searchInterval = 'Look for new events'

test('connects an iCloud account, and a rejected password shows the message and empties the field', async ({
  page,
}) => {
  await page.goto(calendars)
  await page.getByRole('button', { name: 'Connect iCloud' }).first().click()
  const form = dialog(page)
  await expect(form).toBeVisible()
  const interval = form.getByLabel('Read every')
  await expect(interval).toHaveValue('900')
  await expect(interval.getByRole('option', { name: 'Interval of the server' })).toHaveCount(0)
  await expectAccessible(page)

  await form.getByLabel('Apple ID').fill('bea@')
  await form.getByRole('button', { name: 'Connect', exact: true }).click()
  await expect(form.getByLabel('Apple ID')).toHaveAccessibleDescription(/Enter a complete email address/)
  await form.getByLabel('Apple ID').fill('bea@icloud.example')
  await form.getByLabel('App-specific password').fill('wrong-password')
  await form.getByRole('button', { name: 'Connect', exact: true }).click()
  await expect(form.getByRole('alert')).toContainText('iCloud did not accept')
  await expect(form.getByLabel('Apple ID')).toHaveValue('bea@icloud.example')
  await expect(form.getByLabel('App-specific password')).toHaveValue('')
  await expect(form.getByLabel('App-specific password')).toBeFocused()

  await form.getByLabel('App-specific password').fill('abcd-efgh-ijkl-mnop')
  await form.getByLabel('Read every').selectOption('3600')
  await form.getByRole('button', { name: 'Connect', exact: true }).click()
  await expect(form).toBeHidden()
  await expect(page.getByText('The iCloud account is connected.')).toBeVisible()
  await expect(account(page, 'bea@icloud.example')).toContainText('Connected')
  await expect(account(page, 'bea@icloud.example')).toContainText('iCloud · every hour')
  const panel = await openAccount(page, 'bea@icloud.example')
  await expect(panel.getByLabel(searchInterval)).toHaveValue('3600')
})

test('replaces the password of an account that needs attention', async ({ page }) => {
  await page.goto(calendars)
  const row = account(page, 'anna@icloud.example')
  await expect(row).toContainText('Needs attention')
  const panel = await openAccount(page, 'anna@icloud.example')
  await expect(panel).toContainText('iCloud no longer accepts the app-specific password')
  await expect(panel.getByRole('button', { name: 'Replace password' })).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(panel).toBeHidden()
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
  await expect(page.getByRole('button', { name: 'Open anna@icloud.example' })).toBeFocused()
})

test('changes the read interval and keeps it after a reload', async ({ page }) => {
  await page.goto(calendars)
  const panel = await openAccount(page, 'anna@work.example')
  const select = panel.getByLabel(searchInterval)
  await expect(select).toHaveValue('900')
  await select.selectOption('21600')
  await expect(page.getByText('Calbridge now reads anna@work.example every 6 hours.')).toBeVisible()
  await page.reload()
  await expect(select).toHaveValue('21600')
  await page.keyboard.press('Escape')
  await expect(account(page, 'anna@work.example')).toContainText('Google · every 6 hours')
})

test('restores the server interval after saving a custom interval', async ({ page }) => {
  await page.goto(calendars)
  const select = (await openAccount(page, 'anna@example.org')).getByLabel(searchInterval)
  const selected = select.locator('option:checked')
  await expect(select).toHaveValue('')
  await expect(selected).toHaveText('Interval of the server')
  await select.selectOption('1800')
  await expect(page.getByText('Calbridge now reads anna@example.org every 30 minutes.')).toBeVisible()
  await page.reload()
  await expect(select).toHaveValue('1800')
  await expect(select.getByRole('option', { name: 'Interval of the server' })).toHaveCount(1)
  await select.selectOption('')
  await expect(page.getByText('Calbridge now reads anna@example.org at the server interval.')).toBeVisible()
  await page.reload()
  await expect(select).toHaveValue('')
  await expect(selected).toHaveText('Interval of the server')
})

test('confirms the server interval in German', async ({ page }) => {
  await page.goto('/de-DE/calendars')
  await page.getByRole('button', { name: 'anna@work.example öffnen' }).click()
  const select = page
    .getByRole('dialog', { name: 'anna@work.example' })
    .getByLabel('Nach neuen Terminen suchen')
  await expect(select).toHaveValue('900')
  await select.selectOption({ label: 'Intervall des Servers' })
  await expect(
    page.getByText('Calbridge ruft anna@work.example jetzt im Intervall des Servers ab.'),
  ).toBeVisible()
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
