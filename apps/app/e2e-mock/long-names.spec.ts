// SPDX-License-Identifier: Elastic-2.0

import { expect, test, type Locator, type Page } from '@playwright/test'
import { connectionIds, longOfferAddress, makeGrants, makeOpenOffers } from '../mock-api/fixtures'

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

  await page.getByRole('button', { name: `Open ${account}` }).click()
  const dialog = page.getByRole('dialog', { name: account })
  await expectUnclipped(dialog.getByText(account, { exact: true }))
  await expectUnclipped(dialog.getByText(calendar, { exact: true }))
})

test('long calendar names leave connection actions in reach', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await useLongNames(page)

  for (const width of [390, 1280, 1920, 2560]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/en-US/connections')
    const row = page.locator(`[data-connection="${connectionIds.homeToWork}"]:visible`)
    const edit = row.getByRole('button', { name: /Edit the connection/ })
    await expect(edit).toBeVisible()
    const box = (await edit.boundingBox())!
    expect(box.x + box.width).toBeLessThanOrEqual(width)
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)

    await edit.click()
    const dialog = page.getByRole('dialog', { name: `${calendar} to Work` })
    await expectUnclipped(dialog.getByRole('heading', { level: 2 }))
    await expectUnclipped(dialog.getByText(calendar, { exact: true }))
    await dialog.getByRole('button', { name: 'Cancel' }).click()
  }
})

test('open offers show the whole address, the state and every control', async ({ page, request }) => {
  await request.post('/__mock/reset?mode=offers')
  // The panel slides in, and a control still on its way has no final place.
  await page.emulateMedia({ reducedMotion: 'reduce' })
  for (const width of [390, 1280, 1920, 2560]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/en-US/shares')
    const offered = page.getByRole('region', { name: 'Shared by you' })
    await expectUnclipped(offered.getByText(longOfferAddress, { exact: true }))

    const tile = offered.locator('[data-tile]').filter({ hasText: 'ben@example.org' })
    const dialog = page.getByRole('dialog', { name: 'ben@example.org' })
    const expectLines = async (parent: Locator, texts: (string | RegExp)[]) => {
      for (const text of texts) {
        const line = parent.getByText(text, { exact: true })
        await expectUnclipped(line)
        // One line of text is at most 24 pixels high.
        expect((await line.boundingBox())!.height, `${text} at ${width}`).toBeLessThanOrEqual(24)
      }
    }
    const expectInside = async (controls: Locator[]) => {
      for (const control of controls) {
        const box = (await control.boundingBox())!
        expect(box.x).toBeGreaterThanOrEqual(0)
        expect(box.x + box.width).toBeLessThanOrEqual(width)
      }
    }
    const open = tile.getByRole('button', { name: 'Open the shares with ben@example.org' })
    await expectLines(tile, [
      'ben@example.org',
      /^Invitation from/,
      'No calendar chosen yet',
      'Busy',
      'Waiting for an answer',
    ])
    await expectInside([open, tile.getByRole('button', { name: /^Withdraw/ })])
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)

    await open.click()
    await expectLines(dialog, ['ben@example.org', 'Open', 'Choose the calendar you want to share.'])
    await expectInside([
      dialog.getByLabel('Source calendar'),
      dialog.getByRole('button', { name: 'Set source' }),
      dialog.getByLabel('Change the level'),
      dialog.getByRole('button', { name: 'Withdraw', exact: true }),
    ])
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
  }
})

for (const locale of ['en-US', 'de-DE'])
  test(`long names stay readable in the panel and in the question on a phone in ${locale}`, async ({
    page,
    request,
  }) => {
    await request.post('/__mock/reset')
    await useLongNames(page)
    await page.setViewportSize({ width: 360, height: 800 })
    await page.emulateMedia({ reducedMotion: 'reduce' })
    const names = ['Cem', 'Ben'].map((name) => name + 'VeranstaltungskoordinationNordwest'.repeat(3))
    for (const name of names) {
      await request.post('/__mock/person')
      await request.post('/v1/shares', {
        data: {
          email: longOfferAddress,
          level: 'busy',
          source_calendar_id: makeGrants()[0]!.calendars[0]!.id,
        },
      })
      const { token } = await (await request.get('/__mock/offer')).json()
      await request.post(`/__mock/person?name=recipient&accepts=${name}`)
      await request.post('/v1/shares/accept', { data: { token } })
    }
    await request.post('/__mock/person')
    await page.goto(`/${locale}/shares`)
    await page.locator('[data-tile]').filter({ hasText: longOfferAddress }).getByRole('button').click()
    const panel = page.getByRole('dialog')
    for (const name of names) await expectUnclipped(panel.locator('li').getByText(name))
    await expectUnclipped(panel)

    await panel.locator('li').first().getByRole('button').click()
    const ask = page.getByRole('alertdialog')
    const question = ask.getByText(calendar)
    await expect(question).toContainText(account)
    await expect(question).toContainText(longOfferAddress)
    await expectUnclipped(question)
    for (const part of [ask, question, ...(await ask.getByRole('button').all())]) {
      const box = (await part.boundingBox())!
      expect(box.x).toBeGreaterThanOrEqual(0)
      expect(box.x + box.width).toBeLessThanOrEqual(360)
      expect(box.y).toBeGreaterThanOrEqual(0)
      expect(box.y + box.height).toBeLessThanOrEqual(800)
    }
  })

test('the head of a panel holds its whole title with enlarged text on a phone', async ({ page, request }) => {
  await request.post('/__mock/reset?mode=offers')
  await page.setViewportSize({ width: 390, height: 844 })
  await page.emulateMedia({ reducedMotion: 'reduce' })
  await useLongNames(page)
  for (const path of [
    `calendars?account=${makeGrants()[0]!.id}`,
    `connections?connection=${connectionIds.homeToWork}`,
    `shares?share=${makeOpenOffers()[1]!.id}`,
  ]) {
    await page.goto('/en-US/' + path)
    await page.addStyleTag({ content: 'html {font-size:200%}' })
    const dialog = page.getByRole('dialog')
    const title = dialog.getByRole('heading', { level: 2 })
    await expectUnclipped(title)
    const overlap = await dialog.evaluate((element) => {
      const head = element.querySelector('[data-slot=sheet-header]')!
      const text = head.querySelector('h2')!.parentElement!.getBoundingClientRect()
      // The button of the menu lies beside the title, out of the flow.
      const content = [...head.parentElement!.children].find(
        (child) => child !== head && getComputedStyle(child).position !== 'absolute',
      )!
      return Math.max(
        text.bottom - content.getBoundingClientRect().top,
        element.getBoundingClientRect().top - text.top,
      )
    })
    expect(overlap, path).toBeLessThanOrEqual(0)
  }
})
