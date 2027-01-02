// SPDX-License-Identifier: Elastic-2.0

import { expect, test } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'
import { connectionIds } from '../mock-api/fixtures'

for (const locale of ['en-US', 'de-DE']) {
  test('gone calendars in ' + locale, async ({ page, request }) => {
    const de = locale === 'de-DE'
    if (de) await page.setViewportSize({ width: 360, height: 800 })
    expect((await request.post('/__mock/reset?mode=gone')).ok()).toBe(true)
    const open = (name: string) =>
      page.getByRole('button', { name: de ? name + ' öffnen' : 'Open ' + name, exact: true }).click()
    await page.goto('/' + locale + '/calendars')
    await open('anna@example.org')
    const panel = page.getByRole('dialog')
    await expect(panel.getByText(de ? /Bei Google gelöscht/ : /Deleted at Google/)).toBeVisible()
    await expect(panel.getByRole('switch', { name: /Family/ })).toBeVisible()
    await expect(panel.getByRole('switch', { name: /Home/ })).toHaveCount(0)
    await expectAccessible(page)
    const shared = de
      ? /Der freigegebene Kalender ist nicht mehr verfügbar/
      : /The shared calendar is no longer available/
    await page.goto('/' + locale + '/shares')
    const tiles = page.locator('[data-tile]')
    const attention = tiles.filter({ hasText: de ? 'Prüfbedürftig' : 'Needs attention' })
    await expect(attention).toHaveCount(2)
    await expectAccessible(page)
    const person = (name: string) => tiles.filter({ hasText: name }).locator('[data-tile-open]')
    await page
      .getByRole('region', { name: de ? 'Mit dir geteilt' : 'Shared with you' })
      .locator('[data-tile-open]')
      .click()
    await expect(panel.getByText(shared)).toBeVisible()
    await expectAccessible(page)
    await page.keyboard.press('Escape')
    await expect(panel).toHaveCount(0)
    await person('sam@example.org').click()
    await expect(panel.getByText(de ? /Beende die Freigabe, wenn/ : /End the share if/)).toBeVisible()
    await expectAccessible(page)
    await page.keyboard.press('Escape')
    await expect(panel).toHaveCount(0)
    const source = de ? 'Quellkalender' : 'Source calendar'
    const absent = async () => {
      await expect(page.getByRole('option', { name: /Home|Alex/ })).toHaveCount(0)
    }
    await person('test@example.org').click()
    await expect(panel.getByLabel(source)).toBeVisible()
    await absent()
    await page.keyboard.press('Escape')
    await expect(panel).toHaveCount(0)
    await page
      .getByRole('button', { name: de ? 'Kalender teilen' : 'Share calendars' })
      .first()
      .click()
    await expect(page.getByRole('dialog').getByLabel(source)).toBeVisible()
    await absent()
    const list = '/' + locale + '/connections?view=list'
    await page.goto(list)
    await page.getByRole('button', { name: de ? 'Neue Verbindung' : 'New connection' }).click()
    await page.getByLabel(source).selectOption({ label: 'Family (anna@example.org)' })
    await expect(page.getByLabel(de ? 'Zielkalender' : 'Target calendar')).toBeVisible()
    await absent()
    for (const id of [
      connectionIds.homeToWork,
      connectionIds.privateToHome,
      '0197f2a0-0000-7000-8000-000000000207',
    ]) {
      await page.goto(list + '&connection=' + id)
      const dialog = page.getByRole('dialog')
      await expect(
        dialog.getByText(
          id.endsWith('207') ? shared : de ? /Der Kalender Home von anna/ : /The calendar Home of anna/,
        ),
      ).toBeVisible()
      if (id !== connectionIds.homeToWork) continue
      await dialog.getByRole('button', { name: de ? 'Mehr' : 'More', exact: true }).click()
      await page.getByRole('menuitem', { name: de ? 'Löschen' : 'Delete', exact: true }).click()
      const ask = page.getByRole('alertdialog')
      await expect(
        ask.getByRole('radio', { name: de ? 'Kopien entfernen' : 'Remove the copies' }),
      ).toBeChecked()
      await expect(ask.getByRole('radio', { name: de ? 'Kopien behalten' : 'Keep the copies' })).toBeVisible()
      await expectAccessible(page)
    }
  })
}
