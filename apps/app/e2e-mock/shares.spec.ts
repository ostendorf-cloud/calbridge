// SPDX-License-Identifier: Elastic-2.0

import { expect, test } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'
import { makeGrants } from '../mock-api/fixtures'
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

for (const { locale, share, field, send, error, sent, failed, withdraw } of [
  {
    locale: 'en-US',
    share: 'Share calendars',
    field: 'Email address',
    send: 'Send offer',
    error: 'Enter a complete email address, for example name@example.org.',
    sent: 'The offer is sent.',
    failed:
      'Calbridge saved the offer but could not send the email. Select "Withdraw offer", then send a new offer.',
    withdraw: 'Withdraw offer',
  },
  {
    locale: 'de-DE',
    share: 'Kalender teilen',
    field: 'E-Mail-Adresse',
    send: 'Angebot senden',
    error: 'Gib eine vollständige E-Mail-Adresse ein, zum Beispiel name@example.org.',
    sent: 'Das Angebot wurde gesendet.',
    failed:
      'Calbridge hat das Angebot gespeichert, konnte die E-Mail aber nicht senden. Wähle „Angebot zurückziehen“ und sende danach ein neues Angebot.',
    withdraw: 'Angebot zurückziehen',
  },
]) {
  test(`a wrong address stays editable until the offer is sent in ${locale}`, async ({ page }) => {
    const offers: string[] = []
    page.on('request', (request) => {
      if (request.method() === 'POST' && request.url().endsWith('/v1/shares'))
        offers.push(request.postDataJSON().email)
    })
    await page.goto(`/${locale}/calendars`)
    await page.getByRole('button', { name: share }).first().press('Enter')
    const dialog = page.getByRole('dialog')
    const email = dialog.getByLabel(field)
    // The app finds the first two. Only the server refuses the third.
    for (const wrong of ['', 'ben@', 'ben..x@example.org']) {
      await email.fill(wrong)
      await dialog.getByRole('button', { name: send }).press('Enter')
      await expect(email).toHaveAccessibleDescription(new RegExp(error))
      await expect(email).toBeFocused()
      await expect(email).toHaveValue(wrong)
    }
    expect(offers).toEqual(['ben..x@example.org'])
    await email.fill('ben@example.org')
    await email.press('Enter')
    await expect(dialog).toHaveCount(0)
    await expect(page.locator('[data-sonner-toast]')).toHaveText([sent])
    await expect(page.getByText('ben@example.org', { exact: true })).toBeVisible()
  })

  test(`an offer whose email fails says how to go on in ${locale}`, async ({ page }) => {
    await page.route('**/v1/shares', async (route) => {
      if (route.request().method() !== 'POST') return route.fallback()
      const response = await route.fetch()
      expect(response.status()).toBe(201)
      await route.fulfill({ response, json: { ...(await response.json()), email_sent: false } })
    })
    await page.goto(`/${locale}/calendars`)
    await page.getByRole('button', { name: share }).first().press('Enter')
    const dialog = page.getByRole('dialog')
    await dialog.getByLabel(field).fill('ben@example.org')
    await dialog.getByRole('button', { name: send }).press('Enter')
    await expect(dialog).toHaveCount(0)
    const toast = page.locator('[data-sonner-toast]')
    await expect(toast).toHaveText([failed])
    await expect(toast).toHaveAttribute('data-type', 'error')
    await expect(page.getByText('ben@example.org', { exact: true })).toBeVisible()
    await expect(page.getByRole('button', { name: withdraw, exact: true })).toBeVisible()
  })
}

for (const source of [true, false])
  test(`accepting an offer ${source ? 'with' : 'without'} a source names the next step`, async ({
    page,
    request,
  }) => {
    await request.post('/v1/shares', {
      data: {
        email: 'ben@example.org',
        level: 'title',
        ...(source ? { source_calendar_id: makeGrants()[0]!.calendars[0]!.id } : {}),
      },
    })
    const { token } = await (await request.get('/__mock/offer')).json()
    const open = async () => {
      await page.goto('about:blank')
      await page.goto('/en-US/shares/accept#' + token)
    }
    const accept = page.getByRole('button', { name: 'Accept', exact: true })
    const refused = page.getByRole('alert').filter({ hasText: 'This share link does not work.' })

    await open()
    await accept.press('Enter')
    await expect(refused).toContainText('signed in with the account that should get the share')
    await expect(accept).toBeFocused()

    await request.post('/__mock/person?name=recipient')
    await open()
    await accept.press('Enter')
    await expect(page).toHaveURL(/calendars$/)
    await expect(page.getByRole('heading', { level: 1 })).toBeFocused()
    const received = page.getByRole('region', { name: 'Shared with you' })
    if (source) {
      await expect(page.getByText('The share is accepted. Choose its target calendar under')).toBeVisible()
      await expect(received).toContainText('Choose a target calendar to get the events.')
      await received.getByRole('link', { name: 'Connections' }).press('Enter')
      await expect(page).toHaveURL(/connections/)
    } else {
      await expect(
        page.getByText('The share is accepted. Anna Muster has not chosen a calendar'),
      ).toBeVisible()
      await expect(received.getByRole('link')).toHaveCount(0)
    }
    await expect(received.getByRole('combobox')).toHaveCount(0)

    await open()
    await accept.press('Enter')
    await expect(refused).toBeVisible()
  })

test('the keyboard keeps its place after a change on the calendars page', async ({ page, request }) => {
  await request.post('/__mock/reset?mode=offers')
  // A slow answer shows the disabled state that drops the focus.
  await page.route('**/v1/{shares,grants}/**', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 150))
    await route.continue()
  })
  await page.goto('/en-US/calendars')
  const level = page.getByLabel('Change the level').first()
  await level.focus()
  await level.selectOption('title')
  await expect(page.getByText('Open · Level: Title')).toBeVisible()
  await expect(level).toBeFocused()

  await page.getByLabel('Source calendar').selectOption({ label: 'Home (anna@example.org)' })
  await page.getByRole('button', { name: 'Set source' }).press('Enter')
  await expect(page.getByRole('button', { name: 'Set source' })).toHaveCount(0)
  await expect(level).toBeFocused()

  const interval = page.getByLabel('Read every').first()
  await interval.focus()
  await interval.selectOption('300')
  await expect(page.getByText(/now reads anna@example.org every 5 minutes/)).toBeVisible()
  await expect(interval).toBeFocused()

  const holidays = page.getByRole('switch', { name: 'Read Holidays' })
  await holidays.press('Space')
  await expect(holidays).not.toBeChecked()
  await expect(holidays).toBeFocused()

  await page.getByRole('button', { name: 'Remove anna@icloud.example' }).press('Enter')
  await page.getByRole('button', { name: 'Remove account' }).press('Enter')
  await expect(page.getByText('anna@icloud.example')).toHaveCount(0)
  await expect(page.getByRole('heading', { level: 1 })).toBeFocused()
})
