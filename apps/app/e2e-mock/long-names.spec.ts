// SPDX-License-Identifier: Elastic-2.0

import { expect, test, type Locator, type Page } from '@playwright/test'
import { connectionIds, longOfferAddress, makeGrants } from '../mock-api/fixtures'

const account = 'community-calendar-administration-for-the-northern-district@example.org'
const calendar = 'FortbildungskoordinationNordwestUndVeranstaltungsplanung'.repeat(2)

async function useLongNames(page: Page) {
  const grants = makeGrants()
  grants[0]!.email = account
  grants[0]!.calendars[0]!.name = calendar
  await page.route('**/v1/grants', (route) => route.fulfill({ json: { items: grants } }))
}

async function expectUnclipped(text: Locator) {
  await expect(text).toBeVisible()
  expect(await text.evaluate((element) => element.scrollWidth - element.clientWidth)).toBeLessThanOrEqual(1)
}

test('the full calendar and account names can be read on a phone', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await page.setViewportSize({ width: 390, height: 844 })
  await useLongNames(page)
  await page.goto('/en-US/calendars')

  await expectUnclipped(page.getByText(account, { exact: true }))
  await expectUnclipped(page.getByText(calendar, { exact: true }))
})

test('long calendar names leave connection actions in reach', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await useLongNames(page)

  for (const width of [390, 1280, 1920, 2560]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/en-US/connections?view=list')
    const row = page.locator(`[data-connection="${connectionIds.homeToWork}"]:visible`)
    const edit = row.getByRole('button', { name: /Edit the connection/ })
    await expect(edit).toBeVisible()
    const box = (await edit.boundingBox())!
    expect(box.x + box.width).toBeLessThanOrEqual(width)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)

    await edit.click()
    const dialog = page.getByRole('dialog', { name: 'Connection' })
    await expectUnclipped(dialog.getByText(calendar, { exact: false }))
    await dialog.getByRole('button', { name: 'Cancel' }).click()
  }
})

test('open offers show the whole address, the state and every control', async ({ page, request }) => {
  await request.post('/__mock/reset?mode=offers')
  for (const width of [390, 1280, 1920, 2560]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/en-US/calendars')
    const offered = page.getByRole('region', { name: 'Shared by you' })
    await expectUnclipped(offered.getByText(longOfferAddress, { exact: true }))

    const unbound = offered.getByRole('listitem').filter({ hasText: 'ben@example.org' })
    for (const text of ['ben@example.org', 'Open · Level: Busy', 'Choose the calendar you want to share.']) {
      const line = unbound.getByText(text, { exact: true })
      await expectUnclipped(line)
      // One line of text is at most 24 pixels high.
      expect((await line.boundingBox())!.height, `${text} at ${width}`).toBeLessThanOrEqual(24)
    }
    for (const control of [
      unbound.getByLabel('Source calendar'),
      unbound.getByRole('button', { name: 'Set source' }),
      unbound.getByLabel('Change the level'),
      unbound.getByRole('button', { name: 'Withdraw offer' }),
    ]) {
      const box = (await control.boundingBox())!
      expect(box.x).toBeGreaterThanOrEqual(0)
      expect(box.x + box.width).toBeLessThanOrEqual(width)
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
  }
})
