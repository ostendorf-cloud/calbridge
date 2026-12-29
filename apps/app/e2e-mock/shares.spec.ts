// SPDX-License-Identifier: Elastic-2.0

import { expect, test } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'
import { expectPhoneTarget } from './phone'

test.beforeEach(async ({ request }) => {
  expect((await request.post('/__mock/reset')).ok()).toBe(true)
})

for (const de of [false, true]) {
  test(`closed entries in ${de ? 'German' : 'English'}`, async ({ page, request }) => {
    if (de) {
      await page.setViewportSize({ width: 360, height: 800 })
      await page.emulateMedia({ colorScheme: 'dark' })
    }
    expect((await request.post('/__mock/closed')).ok()).toBe(true)
    await page.goto(de ? '/de-DE/calendars' : '/en-US/calendars')
    const button = (name: string | RegExp) => page.getByRole('button', { name, exact: true })
    const trigger = button(de ? 'Beendet' : 'Ended')
    await expect(trigger).toHaveAttribute('aria-expanded', 'false')
    await expect(page.getByRole('heading').last()).toContainText(de ? 'Beendet' : 'Ended')
    await trigger.press('Enter')
    await expect(page.getByText(de ? /Abgelaufen am/ : /Expired on/)).toBeVisible()
    await expect(page.locator('main')).not.toContainText(/0000089\d/)
    await expect(button(/Sam/)).toHaveCount(0)
    await expect(page.getByText(de ? /Kopien werden noch/ : /copies are still/)).toBeVisible()
    await expectAccessible(page)
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
    const confirm = (name: string) =>
      page.getByRole('alertdialog').getByRole('button', { name, exact: true }).click()
    await button(/Robin/).press('Enter')
    if (de) {
      await expectPhoneTarget(button('Abbrechen'))
      await expectPhoneTarget(
        page.getByRole('alertdialog').getByRole('button', { name: 'Entfernen', exact: true }),
      )
    }
    await confirm(de ? 'Entfernen' : 'Remove')
    await expect(trigger).toBeFocused()
    await expect(page.getByText('Robin')).toHaveCount(0)
    const all = de ? 'Alle entfernen' : 'Remove all'
    await button(all).click()
    await confirm(all)
    await expect(button(all)).toHaveCount(0)
    await expect(page.getByText('Sam')).toBeVisible()
    expect((await request.post('/__mock/cleanup')).ok()).toBe(true)
    await page.evaluate(() => window.dispatchEvent(new Event('focus')))
    await button(/Sam/).click()
    await confirm(de ? 'Entfernen' : 'Remove')
    await expect(trigger).toHaveCount(0)
    await expect(page.getByRole('heading', { level: 1 })).toBeFocused()
  })
}

test('ending without copies offers immediate removal', async ({ page }) => {
  await page.goto('/en-US/calendars')
  const end = page.getByRole('button', { name: 'End share' })
  await expect(end).toBeVisible()
  await expect(page.getByRole('button', { name: 'Ended' })).toHaveCount(0)
  await end.click()
  const dialog = page.getByRole('alertdialog')
  await expect(dialog).toContainText('no copies to remove')
  await dialog.getByRole('button', { name: 'End share' }).click()
  await dialog.getByRole('button', { name: 'Remove entry' }).click()
  await expect(page.getByText('Nothing shared yet')).toBeVisible()
})

test('ending a connected share waits for cleanup', async ({ page }) => {
  await page.goto('/en-US/connections')
  await page.getByRole('button', { name: 'New connection' }).click()
  const sheet = page.getByRole('dialog')
  await sheet
    .getByLabel('Source calendar')
    .selectOption({ label: await sheet.getByRole('option', { name: /Shared by Alex/ }).innerText() })
  await sheet.getByLabel('Target calendar').selectOption({ label: 'Home (anna@example.org)' })
  await sheet.getByRole('button', { name: 'Create connection' }).click()
  await expect(page.getByText(/The sender sets/)).toBeVisible()
  await page.goto('/en-US/calendars')
  await expect(page.getByText('Copied to Home')).toBeVisible()
  await page.getByRole('button', { name: 'End share' }).click()
  const dialog = page.getByRole('alertdialog')
  await expect(dialog).toContainText('your target calendar')
  await dialog.getByRole('button', { name: 'End share' }).click()
  await page.getByRole('button', { name: 'Ended', exact: true }).click()
  await expect(dialog).toHaveCount(0)
  await expect(page.getByText(/copies are still being removed/)).toBeVisible()
})

test('shared sources distinguish seconds and ties without IDs', async ({ page }) => {
  await page.route('**/v1/shares?*', async (route) => {
    const response = await route.fetch()
    const {
      items: [share],
    } = await response.json()
    const items = ['06', '41', '41'].map((seconds, index) => ({
      ...share,
      id: share.id.slice(0, -1) + index,
      accepted_at: `2026-12-29T13:02:${seconds}Z`,
    }))
    await route.fulfill({ json: { items, next_cursor: null } })
  })
  await page.goto('/en-US/connections')
  await page.getByRole('button', { name: 'New connection' }).press('Enter')
  const options = page.getByRole('option', { name: /Shared by Alex · Title/ })
  await expect(options).toHaveCount(3)
  const labels = await options.allTextContents()
  expect(new Set(labels).size).toBe(3)
  expect(labels[0]).toContain(':06')
  expect(labels[1]).toContain(':41')
  expect(labels.join(' ')).not.toMatch(/0000089\d/)
})

for (const missing of [false, true]) {
  test(`ending rechecks the share when it ${missing ? 'disappears' : 'connects'} during confirmation`, async ({
    page,
  }) => {
    await page.goto('/en-US/calendars')
    await page.getByRole('button', { name: 'End share' }).press('Enter')
    const dialog = page.getByRole('alertdialog')
    await expect(dialog).toContainText('no copies to remove')
    await page.route('**/v1/shares?*', async (route) => {
      const response = await route.fetch()
      const {
        items: [share],
      } = await response.json()
      await route.fulfill({
        json: { items: missing ? [] : [{ ...share, connected: true, ending: true }], next_cursor: null },
      })
    })
    await dialog.getByRole('button', { name: 'End share' }).press('Enter')
    if (missing) await expect(page.getByText('Nothing shared yet')).toBeVisible()
    else await expect(page.getByRole('button', { name: 'Ended', exact: true })).toBeVisible()
    await expect(dialog).toHaveCount(0)
    if (!missing) {
      await page.getByRole('button', { name: 'Ended', exact: true }).press('Enter')
      await expect(page.getByText(/copies are still being removed/)).toBeVisible()
    }
  })
}
