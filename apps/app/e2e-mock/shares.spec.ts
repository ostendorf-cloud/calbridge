// SPDX-License-Identifier: Elastic-2.0

import { expect, test, type APIRequestContext, type Locator, type Page } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'
import { makeGrants } from '../mock-api/fixtures'
import { expectPhoneTarget } from './phone'

const tile = (page: Page, text: string) => page.locator('[data-tile]').filter({ hasText: text })
const person = (page: Page, name: string) =>
  page.getByRole('button', { name: `Open the shares with ${name}`, exact: true })
const heading = (page: Page) => page.getByRole('heading', { level: 1 })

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
    await page.goto(de ? '/de-DE/shares' : '/en-US/shares')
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
  await page.goto('/en-US/shares')
  await person(page, 'Alex').press('Enter')
  const end = page.getByRole('button', { name: 'End share' })
  await expect(end).toBeVisible()
  await expect(page.getByRole('button', { name: 'Ended' })).toHaveCount(0)
  await end.click()
  const dialog = page.getByRole('alertdialog')
  await expect(dialog).toContainText('no copies to remove')
  await dialog.getByRole('button', { name: 'End share' }).click()
  await dialog.getByRole('button', { name: 'Remove entry' }).click()
  await expect(page.getByText('Nothing shared yet')).toBeVisible()
  await expect(page).toHaveURL(/shares$/)
  await expect(heading(page)).toBeFocused()
})

test('an ended share whose entry stays leaves the focus on the page', async ({ page }) => {
  await page.goto('/en-US/shares')
  await person(page, 'Alex').press('Enter')
  await page.getByRole('button', { name: 'End share' }).press('Enter')
  const dialog = page.getByRole('alertdialog')
  await dialog.getByRole('button', { name: 'End share' }).press('Enter')
  await dialog.getByRole('button', { name: 'Keep entry' }).press('Enter')
  await expect(dialog).toHaveCount(0)
  await expect(page.getByRole('dialog')).toHaveCount(0)
  await expect(page.getByRole('button', { name: 'Ended', exact: true })).toBeVisible()
  await expect(page.locator('main :focus')).toHaveCount(1)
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
  await page.goto('/en-US/shares')
  await expect(tile(page, 'Alex')).toContainText('Copied to Home')
  await person(page, 'Alex').click()
  await expect(page.getByRole('dialog').getByText('Copied to Home')).toBeVisible()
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
    await page.goto('/en-US/shares')
    await person(page, 'Alex').press('Enter')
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
      'Calbridge saved the offer but could not send the email. Select "Withdraw", then send a new offer.',
    withdraw: 'Withdraw the offer to ben@example.org',
  },
  {
    locale: 'de-DE',
    share: 'Kalender teilen',
    field: 'E-Mail-Adresse',
    send: 'Angebot senden',
    error: 'Gib eine vollständige E-Mail-Adresse ein, zum Beispiel name@example.org.',
    sent: 'Das Angebot wurde gesendet.',
    failed:
      'Calbridge hat das Angebot gespeichert, konnte die E-Mail aber nicht senden. Wähle „Zurückziehen“ und sende danach ein neues Angebot.',
    withdraw: 'Angebot an ben@example.org zurückziehen',
  },
]) {
  test(`a wrong address stays editable until the offer is sent in ${locale}`, async ({ page }) => {
    const offers: string[] = []
    page.on('request', (request) => {
      if (request.method() === 'POST' && request.url().endsWith('/v1/shares'))
        offers.push(request.postDataJSON().email)
    })
    await page.goto(`/${locale}/shares`)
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
    await page.goto(`/${locale}/shares`)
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
    await expect(page).toHaveURL(/shares$/)
    await expect(page.getByRole('heading', { level: 1 })).toBeFocused()
    const received = page.getByRole('region', { name: 'Shared with you' })
    const dialog = page.getByRole('dialog', { name: 'Anna Muster' })
    // The name of the sender's calendar stays with the sender.
    await expect(received).toContainText('Shared calendar')
    await expect(received).not.toContainText('Home')
    if (source) {
      await expect(page.getByText('The share is accepted. Choose its target calendar under')).toBeVisible()
      await expect(received).toContainText('Choose a target calendar')
      await person(page, 'Anna Muster').press('Enter')
      await expect(dialog).toContainText('Choose a target calendar to get the events.')
      await expect(dialog.getByRole('combobox')).toHaveCount(0)
      await dialog.getByRole('link', { name: 'Connections' }).press('Enter')
      await expect(page).toHaveURL(/connections/)
    } else {
      await expect(
        page.getByText('The share is accepted. Anna Muster has not chosen a calendar'),
      ).toBeVisible()
      await expect(received).toContainText('Waiting for the other person')
      await person(page, 'Anna Muster').press('Enter')
      await expect(dialog).toContainText('Anna Muster has not chosen a calendar yet.')
      await expect(dialog.getByRole('link')).toHaveCount(0)
      await expect(dialog.getByRole('combobox')).toHaveCount(0)
    }

    await open()
    await accept.press('Enter')
    await expect(refused).toBeVisible()
  })

test('the keyboard keeps its place after a change in the panels', async ({ page, request }) => {
  await request.post('/__mock/reset?mode=offers')
  // A slow answer shows the disabled state that drops the focus.
  await page.route('**/v1/{shares,grants}/**', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 150))
    await route.continue()
  })
  await page.goto('/en-US/shares')
  await person(page, 'ben@example.org').press('Enter')
  const level = page.getByLabel('Change the level')
  await level.focus()
  await level.selectOption('title')
  await expect(tile(page, 'ben@example.org')).toContainText('Title')
  await expect(level).toBeFocused()

  await page.getByLabel('Source calendar').selectOption({ label: 'Home (anna@example.org)' })
  await page.getByRole('button', { name: 'Set source' }).press('Enter')
  await expect(page.getByRole('button', { name: 'Set source' })).toHaveCount(0)
  await expect(level).toBeFocused()
  await page.keyboard.press('Escape')
  await expect(person(page, 'ben@example.org')).toBeFocused()

  await page.goto('/en-US/calendars')
  await page.getByRole('button', { name: 'Open anna@example.org' }).press('Enter')
  const interval = page.getByLabel('Look for new events')
  await interval.focus()
  await interval.selectOption('300')
  await expect(page.getByText(/now reads anna@example.org every 5 minutes/)).toBeVisible()
  await expect(interval).toBeFocused()

  const holidays = page.getByRole('switch', { name: 'Read Holidays' })
  await holidays.press('Space')
  await expect(holidays).not.toBeChecked()
  await expect(holidays).toBeFocused()
  await page.keyboard.press('Escape')

  await page.getByRole('button', { name: 'Open anna@icloud.example' }).press('Enter')
  const panel = page.getByRole('dialog', { name: 'anna@icloud.example' })
  await panel.getByRole('button', { name: 'More' }).press('Enter')
  await page.getByRole('menuitem', { name: 'Remove account' }).press('Enter')
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove account' }).press('Enter')
  await expect(page.getByText('anna@icloud.example')).toHaveCount(0)
  await expect(panel).toHaveCount(0)
  await expect(heading(page)).toBeFocused()
})

/** Two offers to one person, the address once in capitals, and the mail tokens to accept them. */
async function offerTwice(request: APIRequestContext) {
  const [home, family] = makeGrants()[0]!.calendars
  const offers: { id: string; token: string }[] = []
  for (const [email, calendar] of [
    ['ben@example.org', home],
    ['Ben@Example.org', family],
  ] as const) {
    const response = await request.post('/v1/shares', {
      data: { email, level: 'busy', source_calendar_id: calendar!.id },
    })
    const { id } = await response.json()
    offers.push({ id, token: (await (await request.get('/__mock/offer')).json()).token })
  }
  return offers
}

test('the shares of one person are in one tile, and its panel changes and ends each of them', async ({
  page,
  request,
}) => {
  const [first, second] = await offerTwice(request)
  await page.goto('/en-US/shares')
  const mine = tile(page, 'ben@example.org')
  await expect(mine).toHaveCount(1)
  await expect(mine.getByRole('listitem')).toHaveText([/Family.*Busy/, /Home.*Busy/])
  await expect(mine.getByRole('button', { name: /Withdraw/ })).toHaveCount(0)

  await person(page, 'ben@example.org').press('Enter')
  const dialog = page.getByRole('dialog', { name: 'ben@example.org' })
  await expect(page).toHaveURL(new RegExp(`share=${second!.id}$`))
  const block = (id: string) => dialog.locator(`[data-share="${id}"]`)
  await expect(block(first!.id)).toContainText('anna@example.org')
  await block(first!.id).getByLabel('Change the level').selectOption('details')
  // An open dialog hides the page behind it from the roles.
  await expect(mine.locator('li')).toHaveText([/Family.*Busy/, /Home.*Details/])

  // The share in the address ends. The panel stays with the other one.
  await block(second!.id).getByRole('button', { name: 'Withdraw' }).press('Enter')
  const ask = page.getByRole('alertdialog')
  await ask.getByRole('button', { name: 'Withdraw' }).press('Enter')
  await ask.getByRole('button', { name: 'Remove entry' }).press('Enter')
  await expect(ask).toHaveCount(0)
  await expect(page).toHaveURL(new RegExp(`share=${first!.id}$`))
  await expect(dialog.locator('[data-share]')).toHaveCount(1)
  await expect(dialog.or(dialog.locator('*')).and(page.locator(':focus'))).toHaveCount(1)

  // The last one ends. The panel closes.
  await block(first!.id).getByRole('button', { name: 'Withdraw' }).press('Enter')
  await ask.getByRole('button', { name: 'Withdraw' }).press('Enter')
  await ask.getByRole('button', { name: 'Remove entry' }).press('Enter')
  await expect(dialog).toHaveCount(0)
  await expect(page).toHaveURL(/shares$/)
  await expect(mine).toHaveCount(0)
  await expect(heading(page)).toBeFocused()
})

/** Accepts each offer with the account of the name beside it, and goes back to the sharer. */
async function acceptAs(request: APIRequestContext, ...accepts: [token: string, name: string][]) {
  for (const [token, name] of accepts) {
    await request.post(`/__mock/person?name=recipient&accepts=${encodeURIComponent(name)}`)
    expect((await request.post('/v1/shares/accept', { data: { token } })).ok()).toBe(true)
  }
  await request.post('/__mock/person')
}

/** Connects an accepted share to the calendar "Ben Home" of the recipient. */
async function connectAsRecipient(request: APIRequestContext, share: string) {
  await request.post('/__mock/person?name=recipient')
  const grants = await (await request.get('/v1/grants')).json()
  const response = await request.post('/v1/connections', {
    data: { share_id: share, target_calendar_id: grants.items[0].calendars[0].id },
  })
  expect(response.status()).toBe(201)
}

const question = {
  'en-US': {
    open: (name: string) => `Open the shares with ${name}`,
    end: 'End share',
    withdraw: 'Withdraw',
    cancel: 'Cancel',
    accepted: (name: string) => `${name} accepted this offer.`,
    anyAccepted: /accepted this offer/,
    source: (calendar: string) => `The source calendar is ${calendar} in the account anna@example.org.`,
    target: (calendar: string) => `The target calendar is ${calendar} in the account ben@example.org.`,
    withdrawText: 'ben@example.org can no longer accept it.',
    none: (name: string) => `Sharing with ${name} ends. There are no copies to remove.`,
    connected:
      'ben@example.org no longer gets your events. Calbridge removes the copies from their calendar on the next sync and retries if that fails.',
    received:
      'You no longer get events from Anna Muster. Calbridge removes the copies from your target calendar on the next sync and retries if that fails.',
  },
  'de-DE': {
    open: (name: string) => `Freigaben mit ${name} öffnen`,
    end: 'Freigabe beenden',
    withdraw: 'Zurückziehen',
    cancel: 'Abbrechen',
    accepted: (name: string) => `${name} hat dieses Angebot angenommen.`,
    anyAccepted: /hat dieses Angebot angenommen/,
    source: (calendar: string) => `Der Quellkalender ist ${calendar} im Kalenderkonto anna@example.org.`,
    target: (calendar: string) => `Der Zielkalender ist ${calendar} im Kalenderkonto ben@example.org.`,
    withdrawText: 'ben@example.org kann es dann nicht mehr annehmen.',
    none: (name: string) =>
      `Die Freigabe mit ${name} endet. Es gibt keine Kopien, die entfernt werden müssen.`,
    connected:
      'ben@example.org bekommt deine Termine nicht mehr. Calbridge entfernt die Kopien beim nächsten Abgleich aus dem Kalender der anderen Person und versucht es bei Fehlern erneut.',
    received:
      'Du bekommst keine Termine mehr von Anna Muster. Calbridge entfernt die Kopien beim nächsten Abgleich aus deinem Zielkalender und versucht es bei Fehlern erneut.',
  },
}

for (const locale of ['en-US', 'de-DE'] as const) {
  const text = question[locale]
  const openPerson = (page: Page, name: string) =>
    page.getByRole('button', { name: text.open(name), exact: true }).press('Enter')
  const button = (parent: Page | Locator, name: string) => parent.getByRole('button', { name, exact: true })

  test(`the panel and the question tell apart two accounts behind one address in ${locale}`, async ({
    page,
    request,
  }) => {
    const [home, family] = await offerTwice(request)
    await acceptAs(request, [home!.token, 'Ben Beispiel'], [family!.token, 'Cem Muster'])
    await connectAsRecipient(request, home!.id)
    await request.post('/__mock/person')
    await page.goto(`/${locale}/shares`)
    // The tile takes its name from the newest offer.
    await openPerson(page, 'Cem Muster')
    const panel = page.getByRole('dialog', { name: 'Cem Muster' })
    const block = (id: string) => panel.locator(`[data-share="${id}"]`)
    await expect(panel.getByText(text.anyAccepted)).toHaveCount(2)
    await expect(block(home!.id).getByRole('heading')).toHaveText('Home')
    await expect(block(home!.id)).toContainText(text.accepted('Ben Beispiel'))
    await expect(block(family!.id).getByRole('heading')).toHaveText('Family')
    await expect(block(family!.id)).toContainText(text.accepted('Cem Muster'))
    await expectAccessible(page)

    const ask = page.getByRole('alertdialog')
    const endHome = button(block(home!.id), text.end)
    await endHome.press('Enter')
    await expect(ask).toHaveAccessibleDescription(`${text.connected} ${text.source('Home')}`)
    await expectAccessible(page)
    await button(ask, text.cancel).press('Enter')
    await expect(endHome).toBeFocused()
    await button(block(family!.id), text.end).press('Enter')
    await expect(ask).toHaveAccessibleDescription(`${text.none('ben@example.org')} ${text.source('Family')}`)
  })

  test(`withdrawing names the source from the tile and the panel in ${locale}`, async ({ page, request }) => {
    const home = makeGrants()[0]!.calendars[0]!
    await request.post('/v1/shares', {
      data: { email: 'ben@example.org', level: 'busy', source_calendar_id: home.id },
    })
    await page.goto(`/${locale}/shares`)
    const ask = page.getByRole('alertdialog')
    const expected = `${text.withdrawText} ${text.source('Home')}`
    await tile(page, 'ben@example.org')
      .getByRole('button', { name: new RegExp(text.withdraw, 'i') })
      .press('Enter')
    await expect(ask).toHaveAccessibleDescription(expected)
    await button(ask, text.cancel).press('Enter')
    await expect(ask).toHaveCount(0)
    await openPerson(page, 'ben@example.org')
    await button(page.getByRole('dialog'), text.withdraw).press('Enter')
    await expect(ask).toHaveAccessibleDescription(expected)
  })

  test(`ending a received share names only the own target in ${locale}`, async ({ page, request }) => {
    const [home, family] = await offerTwice(request)
    await acceptAs(request, [home!.token, 'Ben Beispiel'], [family!.token, 'Ben Beispiel'])
    await connectAsRecipient(request, family!.id)
    await page.goto(`/${locale}/shares`)
    await openPerson(page, 'Anna Muster')
    const panel = page.getByRole('dialog', { name: 'Anna Muster' })
    const ask = page.getByRole('alertdialog')
    await expect(panel.getByText(text.anyAccepted)).toHaveCount(0)
    await button(panel.locator(`[data-share="${family!.id}"]`), text.end).press('Enter')
    await expect(ask).toHaveAccessibleDescription(`${text.received} ${text.target('Ben Home')}`)
    await expect(ask).not.toContainText('Family')
    await expect(ask).not.toContainText('anna@example.org')
    await button(ask, text.cancel).press('Enter')
    await expect(ask).toHaveCount(0)

    // This one has no target yet, and the calendar of the question before is gone.
    await button(panel.locator(`[data-share="${home!.id}"]`), text.end).press('Enter')
    await expect(ask).toHaveAccessibleDescription(text.none('Anna Muster'))
  })
}

test('a panel names no accepting account when the names do not differ', async ({ page, request }) => {
  const [home, family] = await offerTwice(request)
  await acceptAs(request, [home!.token, 'Ben Beispiel'])
  const panel = page.getByRole('dialog', { name: 'Ben Beispiel' })
  for (const states of [
    ['Open', 'Accepted'],
    ['Accepted', 'Accepted'],
  ]) {
    await page.goto('/en-US/shares')
    await person(page, 'Ben Beispiel').press('Enter')
    for (const [index, state] of states.entries())
      await expect(panel.locator('[data-share]').nth(index)).toContainText(state)
    await expect(panel.getByText(/accepted this offer/)).toHaveCount(0)
    await page.goto('about:blank')
    if (states[0] === 'Open') await acceptAs(request, [family!.token, 'Ben Beispiel'])
  }
})

test('the question keeps its calendar when the list changes behind it', async ({ page, request }) => {
  const [home] = await offerTwice(request)
  // The page reads the list again on focus only while the copies of an ended share are being removed.
  await request.post('/__mock/closed')
  await page.goto('/en-US/shares')
  await person(page, 'ben@example.org').press('Enter')
  await page.locator(`[data-share="${home!.id}"]`).getByRole('button', { name: 'Withdraw' }).press('Enter')
  const ask = page.getByRole('alertdialog')
  const text = question['en-US']
  await expect(ask).toHaveAccessibleDescription(`${text.withdrawText} ${text.source('Home')}`)
  await request.post(`/v1/shares/${home!.id}/end`)
  const refreshed = page.waitForResponse(/\/v1\/shares\?/)
  await page.evaluate(() => window.dispatchEvent(new Event('focus')))
  await refreshed
  await expect(page.locator('[data-share]')).toHaveCount(1)
  await expect(ask).toHaveAccessibleDescription(`${text.withdrawText} ${text.source('Home')}`)
})

test('received shares of one name count the calendars and name no sender', async ({ page, request }) => {
  const offers = await offerTwice(request)
  await request.post('/__mock/person?name=recipient')
  for (const { token } of offers) await request.post('/v1/shares/accept', { data: { token } })
  await page.goto('/en-US/shares')
  const theirs = tile(page, 'Anna Muster')
  await expect(theirs).toHaveCount(1)
  await expect(theirs).toContainText('2 shared calendars')
  await expect(theirs).not.toContainText('@')
  await person(page, 'Anna Muster').click()
  const dialog = page.getByRole('dialog', { name: 'Anna Muster' })
  await expect(dialog).toHaveAccessibleDescription('2 shared calendars')
  await expect(dialog.locator('[data-share]')).toHaveCount(2)
})

test('an open offer is withdrawn from its tile', async ({ page, request }) => {
  await request.post('/__mock/reset?mode=offers')
  await page.goto('/en-US/shares')
  const withdraw = page.getByRole('button', { name: 'Withdraw the offer to ben@example.org' })
  await withdraw.press('Enter')
  const ask = page.getByRole('alertdialog', { name: 'Withdraw this offer?' })
  await ask.getByRole('button', { name: 'Cancel' }).press('Enter')
  await expect(withdraw).toBeFocused()
  await expect(page.getByRole('dialog')).toHaveCount(0)

  await withdraw.press('Enter')
  await ask.getByRole('button', { name: 'Withdraw' }).press('Enter')
  await page.getByRole('alertdialog').getByRole('button', { name: 'Remove entry' }).press('Enter')
  await expect(withdraw).toHaveCount(0)
  await expect(heading(page)).toBeFocused()
})

test('an unknown share in the address opens nothing', async ({ page }) => {
  await page.goto('/en-US/shares?share=0197f2a0-0000-7000-8000-00000000ffff')
  await expect(page).toHaveURL(/shares$/)
  await expect(page.getByRole('dialog')).toHaveCount(0)
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the shares and a panel have no accessibility violation in ${scheme} mode`, async ({
    page,
    request,
  }) => {
    await request.post('/__mock/reset?mode=offers')
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto('/en-US/shares')
    await expect(person(page, 'Alex')).toBeVisible()
    await expectAccessible(page)
    for (const name of ['ben@example.org', 'Alex']) {
      await person(page, name).press('Enter')
      await expect(page.getByRole('dialog', { name })).toBeVisible()
      await expectAccessible(page)
      await page.keyboard.press('Escape')
      await expect(person(page, name)).toBeFocused()
    }
  })
}
