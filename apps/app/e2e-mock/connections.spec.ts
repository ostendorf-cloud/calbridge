// SPDX-License-Identifier: Elastic-2.0

import { expect, test, type Page } from '@playwright/test'
import { expectAccessible } from '../e2e/fixtures'
import { expectPhoneTarget } from './phone'
import { connectionIds } from '../mock-api/fixtures'

// The view of the connections against the mock API, so the data is fixtures. Elements are found by
// role and label, as a person using a screen reader would find them.

const page_ = '/en-US/connections'

test.beforeEach(async ({ request }) => {
  const response = await request.post('/__mock/reset')
  expect(response.ok()).toBe(true)
})

const edge = (page: Page, text: RegExp | string) => page.getByRole('button', { name: text })
const panel = (page: Page) => page.getByRole('dialog', { name: 'Connection', exact: true })
const heading = (page: Page) => page.getByRole('heading', { name: 'Connections', level: 1 })
const editButton = (page: Page, names: string) =>
  page.getByRole('button', { name: `Edit the connection from ${names}` })

/** A slow answer shows the disabled state that drops the focus, and a refresh that comes after the focus was set. */
const slowAnswers = (page: Page) =>
  page.route('**/v1/connections**', async (route) => {
    await new Promise((resolve) => setTimeout(resolve, 150))
    await route.fallback()
  })
const serverError = {
  status: 500,
  contentType: 'application/problem+json',
  json: { type: 'about:blank', title: 'x', status: 500, code: 'internal' },
}

test('the graph shows the accounts, the calendars and the connections', async ({ page }) => {
  await page.goto(page_)
  await expect(page.getByRole('heading', { name: 'Connections', level: 1 })).toBeVisible()
  const graph = page.getByRole('group', { name: /Graph of your calendars/ })
  await expect(graph).toBeVisible()
  for (const account of ['anna@example.org', 'anna@work.example', 'anna@outlook.example']) {
    await expect(graph.getByText(account)).toBeVisible()
  }
  for (const calendar of ['Home', 'Family', 'Holidays', 'Work', 'Team', 'Outlook', 'Private', 'Birthdays']) {
    await expect(graph.getByText(calendar, { exact: true })).toBeVisible()
  }
  await expect(graph.getByRole('button', { name: /Open the connection/ })).toHaveCount(6)
  // Every status is in words next to its icon.
  await expect(graph.getByText('Paused')).toBeVisible()
  await expect(graph.getByText('Ending')).toBeVisible()
  await expect(graph.getByText('Needs attention').first()).toBeVisible()
  await expect(page.getByRole('link', { name: 'Connections' })).toHaveAttribute('aria-current', 'page')
})

test('a label of a connection covers the curves behind it', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto(page_)
  // The curves take no pointer events, so elementFromPoint would skip them. They take them for this test.
  await page.addStyleTag({ content: '.vue-flow__edge path { pointer-events: stroke !important; }' })
  const labels = page
    .getByRole('group', { name: /Graph of your calendars/ })
    .getByRole('button', { name: /Open the connection/ })
  await expect(labels).toHaveCount(6)
  for (const label of await labels.all()) {
    const box = await label.boundingBox()
    expect(box).not.toBeNull()
    // A curve or a node on top of any point fails. Another label on top is allowed: two labels can share a place.
    const topmost = await label.evaluate((_element, rect) => {
      for (let column = 0; column <= 8; column++) {
        for (let row = 0; row <= 2; row++) {
          const x = rect.x + 2 + ((rect.width - 4) * column) / 8
          const y = rect.y + 2 + ((rect.height - 4) * row) / 2
          if (document.elementFromPoint(x, y)?.closest('button[data-connection]') == null) return false
        }
      }
      return true
    }, box!)
    expect(topmost, await label.innerText()).toBe(true)
  }
})

test('a connection from the graph changes its level and a rule, and the arrow shows it', async ({ page }) => {
  await page.goto(page_)
  await edge(page, /^Home to Work: Busy only/).click()
  await expect(page).toHaveURL(new RegExp(`connection=${connectionIds.homeToWork}`))
  const dialog = panel(page)
  await expect(dialog).toBeVisible()
  await expect(
    dialog.getByText('A change you make to a copy in the target calendar is overwritten'),
  ).toBeVisible()

  await expect(dialog.getByLabel('Level', { exact: true })).toHaveAccessibleDescription(
    'The copy shows the time with the fixed title “Busy”.',
  )
  await dialog.getByLabel('Level', { exact: true }).selectOption('title')
  await dialog.getByRole('group', { name: 'Rule 1' }).getByLabel('Word in the title').fill('doctor')
  await dialog.getByRole('group', { name: 'Rule 2' }).getByLabel('Then').selectOption('busy')
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByRole('status')).toHaveText('The connection is saved.')

  await dialog.getByRole('button', { name: 'Cancel' }).click()
  await expect(dialog).toBeHidden()
  await expect(page).not.toHaveURL(/connection=/)
  await expect(edge(page, /^Home to Work: Title/)).toBeVisible()

  // The saved rules are back on the next open.
  await edge(page, /^Home to Work: Title/).click()
  await expect(dialog.getByRole('group', { name: 'Rule 1' }).getByLabel('Word in the title')).toHaveValue(
    'doctor',
  )
})

test('a rule is added, moved and removed', async ({ page }) => {
  await page.goto(`${page_}?view=list&connection=${connectionIds.privateToHome}`)
  const dialog = panel(page)
  await expect(dialog.getByText('No rules.')).toBeVisible()
  await dialog.getByRole('button', { name: 'Add a rule' }).click()
  await dialog.getByRole('button', { name: 'Add a rule' }).click()
  await dialog.getByRole('group', { name: 'Rule 1' }).getByLabel('Word in the title').fill('first')
  await dialog.getByRole('group', { name: 'Rule 2' }).getByLabel('Only events on a weekend').click()
  await dialog.getByRole('button', { name: 'Move rule 2 up' }).click()
  await expect(dialog.getByRole('group', { name: 'Rule 2' }).getByLabel('Word in the title')).toHaveValue(
    'first',
  )
  await dialog.getByRole('button', { name: 'Remove rule 2' }).click()
  await expect(dialog.getByRole('group', { name: 'Rule 2' })).toHaveCount(0)
  // A rule with no condition is not valid: the save says so and sends nothing.
  await dialog.getByRole('button', { name: 'Add a rule' }).click()
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByText('Choose at least one condition.')).toBeVisible()
})

test('a failed save keeps the input and offers to try again', async ({ page }) => {
  await page.goto(`${page_}?view=list`)
  await page.getByRole('button', { name: 'Edit the connection from Work to Outlook' }).click()
  const dialog = panel(page)
  await dialog.getByLabel('Level', { exact: true }).selectOption('details')
  await dialog.getByRole('button', { name: 'Save' }).click()
  const failure = dialog.getByRole('alert')
  await expect(failure).toContainText('could not be saved')
  await expect(failure).toContainText('The server failed')
  await expect(dialog.getByLabel('Level', { exact: true })).toHaveValue('details')
  await expect(failure.getByRole('button', { name: 'Try again' })).toBeVisible()
})

test('the list works with the keyboard alone', async ({ page }) => {
  await page.goto(`${page_}?view=list`)
  const target = page.getByRole('button', { name: 'Edit the connection from Home to Work' })
  await expect(target).toBeVisible()
  for (let presses = 0; presses < 40; presses += 1) {
    if (await target.evaluate((element) => element === document.activeElement)) break
    await page.keyboard.press('Tab')
  }
  await expect(target).toBeFocused()
  await page.keyboard.press('Enter')
  const dialog = panel(page)
  await expect(dialog).toBeVisible()

  const level = dialog.getByLabel('Level', { exact: true })
  await level.focus()
  await page.keyboard.press('ArrowDown')
  await expect(level).toHaveValue('title')
  const save = dialog.getByRole('button', { name: 'Save' })
  await save.focus()
  await page.keyboard.press('Enter')
  await expect(dialog.getByRole('status')).toHaveText('The connection is saved.')

  // Escape closes, and the focus goes back to the button that opened the panel.
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(target).toBeFocused()
  await expect(page.getByRole('row', { name: /Home.*Work.*Title/ })).toBeVisible()
})

test('closing with unsaved changes asks first, and the address opens the panel after a reload', async ({
  page,
}) => {
  await page.goto(`${page_}?connection=${connectionIds.homeToWork}`)
  const dialog = panel(page)
  await expect(dialog).toBeVisible()
  await page.reload()
  await expect(dialog).toBeVisible()

  await dialog.getByLabel('Level', { exact: true }).selectOption('title')
  await dialog.getByRole('button', { name: 'Cancel' }).click()
  const ask = page.getByRole('alertdialog', { name: 'Discard your changes?' })
  await expect(ask).toBeVisible()
  await ask.getByRole('button', { name: 'Keep editing' }).click()
  await expect(ask).toBeHidden()
  await expect(dialog).toBeVisible()
  await expect(dialog.getByLabel('Level', { exact: true })).toHaveValue('title')

  await page.keyboard.press('Escape')
  await expect(ask).toBeVisible()
  await ask.getByRole('button', { name: 'Discard changes' }).click()
  await expect(dialog).toBeHidden()
  await expect(page).not.toHaveURL(/connection=/)

  // The discarded change is gone at the next open.
  await edge(page, /^Home to Work: Busy only/).click()
  await expect(dialog.getByLabel('Level', { exact: true })).toHaveValue('busy')
})

test('a connection that is ending can be read and not changed', async ({ page }) => {
  await page.goto(`${page_}?view=list&connection=${connectionIds.familyToWork}`)
  const dialog = panel(page)
  await expect(dialog.getByText('This connection is ending. It no longer changes.')).toBeVisible()
  await expect(dialog.getByLabel('Level', { exact: true })).toBeDisabled()
  await expect(dialog.getByRole('button', { name: 'Save' })).toHaveCount(0)
})

test('the status changes without a reload', async ({ page }) => {
  await page.clock.install()
  await page.goto(page_)
  const before = edge(page, /^Work to Family: Busy only Up to date/)
  await expect(before).toBeVisible()
  await page.clock.runFor(31_000)
  await expect(edge(page, /^Work to Family: Busy only Needs attention/)).toBeVisible()
  await expect(before).toHaveCount(0)
})

test('on a phone the list is the default and nothing scrolls sideways', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 740 })
  await page.goto(page_)
  await expect(page.getByRole('list', { name: 'Connections' })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Show as graph' })).toBeVisible()
  const sideways = () =>
    page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)
  expect(await sideways()).toBe(false)

  await page.getByRole('button', { name: 'Edit the connection from Home to Work' }).click()
  const dialog = panel(page)
  await expect(dialog).toBeVisible()
  expect(await sideways()).toBe(false)
  await dialog.getByLabel('Level', { exact: true }).selectOption('title')
  await dialog.getByRole('button', { name: 'Save' }).scrollIntoViewIfNeeded()
  await dialog.getByRole('button', { name: 'Save' }).click()
  await expect(dialog.getByRole('status')).toHaveText('The connection is saved.')
})

for (const scheme of ['light', 'dark'] as const) {
  test(`the views have no accessibility violation in ${scheme} mode`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.goto(page_)
    await expect(page.locator('html')).toHaveClass(scheme === 'dark' ? /dark/ : /^(?!.*dark)/)
    await expect(edge(page, /^Home to Work/)).toBeVisible()
    await expectAccessible(page)

    await page.getByRole('button', { name: 'Show as list' }).click()
    await expect(page).toHaveURL(/view=list/)
    await expect(page.getByRole('table', { name: 'Connections' })).toBeVisible()
    await expectAccessible(page)

    await page.getByRole('button', { name: 'Edit the connection from Home to Work' }).click()
    await expect(panel(page)).toBeVisible()
    await expectAccessible(page)
  })
}

test('the empty states', async ({ page }) => {
  await page.route('**/v1/grants', (route) => route.fulfill({ json: { items: [] } }))
  await page.goto(page_)
  await expect(page.getByRole('heading', { name: 'Connect a calendar account first' })).toBeVisible()

  await page.unroute('**/v1/grants')
  await page.route('**/v1/connections?*', (route) =>
    route.fulfill({ json: { items: [], next_cursor: null } }),
  )
  await page.reload()
  await expect(page.getByRole('heading', { name: 'No connections yet' })).toBeVisible()
})

test('a failed load shows the error and loads again on retry', async ({ page }) => {
  let fail = true
  await page.route('**/v1/connections?*', (route) => (fail ? route.fulfill(serverError) : route.fallback()))
  await slowAnswers(page)
  await page.goto(page_)
  await expect(page.getByRole('alert')).toContainText('This could not be loaded.')
  const retry = page.getByRole('button', { name: 'Try again' })
  const failedAgain = page.waitForResponse('**/v1/connections?*')
  await retry.press('Enter')
  await failedAgain
  await expect(retry).toBeFocused()

  fail = false
  await retry.press('Enter')
  await expect(edge(page, /^Home to Work/)).toBeVisible()
  await expect(heading(page)).toBeFocused()
})

test('a failed refresh keeps the graph and says the status may be old', async ({ page }) => {
  await page.clock.install()
  await page.goto(page_)
  await expect(edge(page, /^Home to Work/)).toBeVisible()
  let fail = true
  await page.route('**/v1/connections?*', (route) => (fail ? route.fulfill(serverError) : route.fallback()))
  await page.clock.runFor(31_000)
  await expect(page.getByRole('alert')).toContainText('could not be refreshed')
  await expect(edge(page, /^Home to Work/)).toBeVisible()
  await expect(page.getByText('This could not be loaded.')).toHaveCount(0)

  const retry = page.getByRole('button', { name: 'Try again' })
  const failedAgain = page.waitForResponse('**/v1/connections?*')
  await retry.press('Enter')
  await failedAgain
  await expect(retry).toBeFocused()

  fail = false
  await retry.press('Enter')
  await expect(page.getByRole('alert')).toHaveCount(0)
  await expect(heading(page)).toBeFocused()
})

for (const locale of ['en-US', 'de-DE']) {
  test(`no two labels of the graph keep clear of each other and of the calendars in ${locale}`, async ({
    page,
  }) => {
    await page.setViewportSize({ width: 1440, height: 900 })
    await page.goto(`/${locale}/connections`)
    const buttons = page.getByRole('group').locator('[data-connection]')
    await expect(buttons).toHaveCount(6)
    const boxes = []
    for (const button of await buttons.all()) {
      const box = await button.boundingBox()
      if (!box) throw new Error('a label has no box')
      boxes.push(box)
    }
    for (const [i, a] of boxes.entries()) {
      for (const b of boxes.slice(i + 1)) {
        const apart =
          a.x + a.width <= b.x || b.x + b.width <= a.x || a.y + a.height <= b.y || b.y + b.height <= a.y
        expect(apart, `labels ${i} and ${boxes.indexOf(b)}`).toBe(true)
      }
    }
    // The label of Private to Home does not lie across the dashed arrow of Family to Work.
    const label = await page.locator(`[data-connection="${connectionIds.privateToHome}"]`).boundingBox()
    if (!label) throw new Error('the label has no box')
    const crossed = await page.evaluate(
      ({ id, box }) => {
        const path = document.getElementById(`connection-${id}`) as SVGPathElement | null
        const matrix = path?.getScreenCTM()
        if (!path || !matrix) throw new Error('the arrow has no path')
        const length = path.getTotalLength()
        for (let i = 0; i <= 200; i++) {
          const point = path.getPointAtLength((length * i) / 200).matrixTransform(matrix)
          if (
            point.x >= box.x &&
            point.x <= box.x + box.width &&
            point.y >= box.y &&
            point.y <= box.y + box.height
          )
            return true
        }
        return false
      },
      { id: connectionIds.familyToWork, box: label },
    )
    expect(crossed).toBe(false)
    // A label does not cover a calendar box.
    const nodes = page.locator('.vue-flow__node-calendar')
    await expect(nodes.first()).toBeVisible()
    for (const node of await nodes.all()) {
      const n = await node.boundingBox()
      if (!n) throw new Error('a calendar has no box')
      for (const [i, a] of boxes.entries()) {
        const apart =
          a.x + a.width <= n.x || n.x + n.width <= a.x || a.y + a.height <= n.y || n.y + n.height <= a.y
        expect(apart, `label ${i} and a calendar`).toBe(true)
      }
    }
  })
}

test('a connection is created with a rule, and its panel opens', async ({ page }) => {
  await page.goto(`${page_}?view=list`)
  await page.getByRole('button', { name: 'New connection' }).click()
  const sheet = page.getByRole('dialog', { name: 'New connection' })
  await sheet.getByRole('button', { name: 'Create connection' }).click()
  await expect(sheet.getByText('This is required.').first()).toBeVisible()

  // Read-only calendars and the source itself are no target.
  await sheet.getByLabel('Source calendar').selectOption({ label: 'Family (anna@example.org)' })
  const options = sheet.getByLabel('Target calendar').locator('option')
  await expect(options.filter({ hasText: 'Holidays' })).toHaveCount(0)
  await expect(options.filter({ hasText: 'Family' })).toHaveCount(0)
  await sheet.getByLabel('Target calendar').selectOption({ label: 'Home (anna@example.org)' })
  await sheet.getByRole('button', { name: 'Add a rule' }).click()
  await sheet.getByRole('group', { name: 'Rule 1' }).getByLabel('Word in the title').fill('gym')
  await expect(sheet.getByText('The first copy starts at the next sync')).toBeVisible()
  await expectAccessible(page)
  await sheet.getByRole('button', { name: 'Create connection' }).click()

  await expect(sheet).toBeHidden()
  await expect(page).toHaveURL(/connection=/)
  await expect(panel(page).getByRole('region', { name: 'State' })).toContainText('Not yet')
  await expect(panel(page).getByRole('group', { name: 'Rule 1' })).toBeVisible()
})

test('a create that fails gives the focus back, and one that succeeds moves it into the panel', async ({
  page,
}) => {
  let fail = true
  await page.route('**/v1/connections', (route) =>
    fail && route.request().method() === 'POST' ? route.fulfill(serverError) : route.fallback(),
  )
  await slowAnswers(page)
  await page.goto(`${page_}?view=list`)
  await page.getByRole('button', { name: 'New connection' }).press('Enter')
  const sheet = page.getByRole('dialog', { name: 'New connection' })
  const source = sheet.getByLabel('Source calendar')
  const target = sheet.getByLabel('Target calendar')
  await source.selectOption({ label: 'Family (anna@example.org)' })
  await target.selectOption({ label: 'Home (anna@example.org)' })
  await sheet.getByRole('button', { name: 'Add a rule' }).press('Enter')
  const word = sheet.getByRole('group', { name: 'Rule 1' }).getByLabel('Word in the title')
  await word.fill('gym')

  const submit = sheet.getByRole('button', { name: 'Create connection' })
  for (const control of [submit, word]) {
    await control.press('Enter')
    await expect(sheet.getByRole('button', { name: 'Creating' })).toBeDisabled()
    await expect(sheet.getByRole('alert')).toBeVisible()
    await expect(control).toBeFocused()
    await expect(source.locator('option:checked')).toHaveText('Family (anna@example.org)')
    await expect(target.locator('option:checked')).toHaveText('Home (anna@example.org)')
    await expect(word).toHaveValue('gym')
  }

  fail = false
  await submit.press('Enter')
  await expect(sheet).toBeHidden()
  await expect(panel(page).getByRole('region', { name: 'State' })).toBeVisible()
  await expect(panel(page).locator(':focus')).toHaveCount(1)
})

test('the one writable calendar chosen as the source leaves a target field that says why', async ({
  page,
}) => {
  await page.route('**/v1/grants', async (route) => {
    const response = await route.fetch()
    const body = (await response.json()) as { items: { calendars: { name: string; writable: boolean }[] }[] }
    for (const calendar of body.items.flatMap((grant) => grant.calendars)) {
      calendar.writable = calendar.name === 'Home'
    }
    await route.fulfill({ response, json: body })
  })
  await page.goto(`${page_}?view=list`)
  await page.getByRole('button', { name: 'New connection' }).click()
  const sheet = page.getByRole('dialog', { name: 'New connection' })
  await sheet.getByLabel('Source calendar').selectOption({ label: 'Home (anna@example.org)' })
  const target = sheet.getByLabel('Target calendar')
  await expect(target.locator('option')).toHaveText(['Choose a calendar'])
  await expect(target).toHaveAccessibleDescription(/cannot be its own target/)
  await expect(sheet.getByText('None of your connected calendars can receive copies')).toHaveCount(0)

  await sheet.getByLabel('Source calendar').selectOption({ label: 'Family (anna@example.org)' })
  await expect(target.locator('option')).toHaveText(['Choose a calendar', 'Home (anna@example.org)'])
  await expect(sheet.getByText('cannot be its own target')).toHaveCount(0)
})

test('a connection is paused and resumed with the keyboard', async ({ page }) => {
  await page.goto(`${page_}?view=list&connection=${connectionIds.homeToWork}`)
  const dialog = panel(page)
  await dialog.getByRole('button', { name: 'Pause' }).focus()
  await page.keyboard.press('Enter')
  await expect(dialog.getByRole('region', { name: 'State' })).toContainText('Paused')
  await dialog.getByRole('button', { name: 'Resume' }).focus()
  await page.keyboard.press('Enter')
  await expect(dialog.getByRole('button', { name: 'Pause' })).toBeVisible()

  await dialog.getByLabel('Level', { exact: true }).selectOption('title')
  await expect(dialog.getByRole('button', { name: 'Pause' })).toBeDisabled()
})

for (const view of ['list', 'graph'] as const) {
  const control = (page: Page) =>
    view === 'list' ? editButton(page, 'Home to Work') : edge(page, /^Home to Work/)

  test(`a delete that removes the copies leaves the connection ending (${view})`, async ({ page }) => {
    await slowAnswers(page)
    await page.goto(`${page_}?view=${view}`)
    await control(page).press('Enter')
    const dialog = panel(page)
    await dialog.getByRole('button', { name: 'Delete' }).press('Enter')
    const ask = page.getByRole('alertdialog', { name: 'Delete this connection?' })
    await expect(ask.getByRole('radio', { name: 'Remove the copies' })).toBeChecked()
    await expectAccessible(page)
    await ask.getByRole('button', { name: 'Delete connection' }).press('Enter')
    await expect(dialog.getByText('This connection is ending. It no longer changes.')).toBeVisible()
    await expect(dialog.getByRole('button', { name: 'Delete' })).toHaveCount(0)
    await expect(dialog).toBeFocused()

    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(control(page)).toBeFocused()
  })

  test(`a delete that keeps the copies removes the connection and closes the panel (${view})`, async ({
    page,
  }) => {
    await slowAnswers(page)
    await page.goto(`${page_}?view=${view}`)
    await control(page).press('Enter')
    await panel(page).getByRole('button', { name: 'Delete' }).press('Enter')
    const ask = page.getByRole('alertdialog')
    await ask.getByRole('radio', { name: 'Keep the copies' }).press('Space')
    await ask.getByRole('button', { name: 'Delete connection' }).press('Enter')
    await expect(panel(page)).toBeHidden()
    await expect(control(page)).toHaveCount(0)
    await expect(heading(page)).toBeFocused()
  })
}

test('an error says what to do, and an ending connection offers to keep the copies', async ({ page }) => {
  await page.goto(`${page_}?view=list`)
  await expect(page.getByRole('row', { name: /The provider did not answer/ })).toBeVisible()
  await page.goto(`${page_}?view=list&connection=${connectionIds.familyToWork}`)
  const dialog = panel(page)
  await expect(dialog.getByRole('region', { name: 'State' })).toContainText(
    'Connect anna@work.example again on the calendars page.',
  )
  await dialog.getByRole('button', { name: 'Keep the copies and delete the connection' }).click()
  await page
    .getByRole('alertdialog')
    .getByRole('button', { name: 'Keep the copies and delete the connection' })
    .click()
  await expect(dialog).toBeHidden()
})

for (const scheme of ['light', 'dark'] as const) {
  test(`creating on a phone has no violation and no sideways scroll in ${scheme} mode`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme })
    await page.setViewportSize({ width: 360, height: 740 })
    await page.goto(page_)
    await page.getByRole('button', { name: 'New connection' }).click()
    await expect(page.getByRole('dialog', { name: 'New connection' })).toBeVisible()
    await expectAccessible(page)
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth),
    ).toBe(false)
  })
}

test('the sidebar shows the development build after the legal links', async ({ page }) => {
  await page.goto(page_)
  const legal = page.getByRole('navigation', { name: 'Legal' })
  await expect(legal.getByRole('link')).toHaveCount(2)
  await expect(legal.getByRole('listitem').last().getByText('dev', { exact: true })).toBeVisible()
  await expect(legal.getByText('Development build dev', { exact: true })).toBeAttached()
})

test('a received calendar has a fixed level and no keep choice', async ({ page }) => {
  await page.goto(page_)
  await page.getByRole('button', { name: 'New connection' }).click()
  const sheet = page.getByRole('dialog', { name: 'New connection' })
  const option = sheet.getByRole('option', { name: /Shared by Alex · Title/ })
  await expect(option).not.toContainText('00000890')
  await sheet.getByLabel('Source calendar').selectOption({ label: await option.innerText() })
  await expect(sheet.getByRole('button', { name: 'Add a rule' })).toHaveCount(0)
  await sheet.getByLabel('Target calendar').selectOption({ label: 'Home (anna@example.org)' })
  await sheet.getByRole('button', { name: 'Create connection' }).press('Enter')
  await expect(panel(page).getByText(/The sender sets/)).toBeVisible()
  await expect(panel(page).getByRole('button', { name: 'Pause' })).toHaveCount(0)
  await panel(page)
    .getByRole('button', { name: /Delete/ })
    .click()
  await expect(page.getByRole('alertdialog')).toContainText('This also ends sharing')
  await expect(page.getByRole('radio')).toHaveCount(0)
})

test('binds an open offer on a German phone screen', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 800 })
  await page.emulateMedia({ colorScheme: 'dark' })
  await page.goto('/de-DE/calendars')
  await page.getByRole('button', { name: 'Kalender teilen' }).first().click()
  const dialog = page.getByRole('dialog', { name: 'Kalender teilen' })
  await dialog.getByLabel('E-Mail-Adresse', { exact: true }).fill('alex@example.org')
  await dialog.getByRole('button', { name: 'Angebot senden' }).click()
  await expect(dialog).toBeHidden()
  await expectPhoneTarget(page.getByLabel('Quellkalender'))
  await expectPhoneTarget(page.getByLabel('Stufe ändern'))
  await expectPhoneTarget(page.getByRole('button', { name: 'Quelle festlegen' }))
  await page.getByLabel('Quellkalender').selectOption({ label: 'Home (anna@example.org)' })
  await page.getByRole('button', { name: 'Quelle festlegen' }).press('Enter')
  await expect(page.getByText('Home (anna@example.org)', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Quelle festlegen' })).toHaveCount(0)
})

for (const width of [360, 1280]) {
  for (const copies of ['remove', 'keep'] as const) {
    test(`delete directly from the list at ${width}px and ${copies} the copies`, async ({ page }) => {
      await page.setViewportSize({ width, height: 800 })
      await slowAnswers(page)
      await page.goto(page_ + '?view=list')
      const remove = page.getByRole('button', { name: 'Delete the connection from Home to Work' })
      await remove.press('Enter')
      const ask = page.getByRole('alertdialog')
      if (width === 360) {
        await expectPhoneTarget(ask.getByRole('button', { name: 'Cancel' }))
        await expectPhoneTarget(ask.getByRole('button', { name: 'Delete connection' }))
      }
      if (copies === 'keep') await ask.getByRole('radio', { name: 'Keep the copies' }).press('Space')
      await ask.getByRole('button', { name: 'Delete connection' }).press('Enter')
      await expect(remove).toHaveCount(0)
      const edit = editButton(page, 'Home to Work')
      if (copies === 'remove') {
        await expect(edit).toBeFocused()
      } else {
        await expect(edit).toHaveCount(0)
        await expect(heading(page)).toBeFocused()
      }
    })
  }
}

for (const view of ['list', 'graph'] as const) {
  test(`a save and a close keep the keyboard focus (${view})`, async ({ page }) => {
    await slowAnswers(page)
    await page.goto(`${page_}?view=${view}`)
    const control = view === 'list' ? editButton(page, 'Home to Work') : edge(page, /^Home to Work/)
    await control.press('Enter')
    const dialog = panel(page)
    await dialog.getByLabel('Level', { exact: true }).selectOption('title')
    const refreshed = page.waitForResponse('**/v1/connections?*')
    await dialog.getByRole('button', { name: 'Save' }).press('Enter')
    await expect(dialog.getByRole('status')).toHaveText('The connection is saved.')
    const cancel = dialog.getByRole('button', { name: 'Cancel' })
    await expect(cancel).toBeFocused()

    // Enter in a field saves as well, and the field keeps the focus.
    await refreshed
    const word = dialog.getByRole('group', { name: 'Rule 1' }).getByLabel('Word in the title')
    await word.fill('doctor')
    await word.press('Enter')
    await expect(dialog.getByRole('status')).toHaveText('The connection is saved.')
    await expect(word).toBeFocused()

    await cancel.press('Enter')
    await expect(dialog).toBeHidden()
    await expect(
      view === 'list'
        ? page.getByRole('row', { name: /Home.*Work.*Title/ })
        : edge(page, /^Home to Work: Title/),
    ).toBeVisible()
    await expect(control).toBeFocused()
  })
}

test('a refresh that comes after the panel closed leaves the focus on the connection', async ({ page }) => {
  await page.goto(page_)
  await edge(page, /^Home to Work/).press('Enter')
  const dialog = panel(page)
  await dialog.getByLabel('Level', { exact: true }).selectOption('title')
  let release = () => {}
  const held = new Promise<void>((resolve) => (release = resolve))
  await page.route('**/v1/connections?*', async (route) => {
    await held
    await route.fallback()
  })
  await dialog.getByRole('button', { name: 'Save' }).press('Enter')
  await expect(dialog.getByRole('status')).toHaveText('The connection is saved.')
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(edge(page, /^Home to Work: Busy only/)).toBeFocused()
  release()
  await expect(edge(page, /^Home to Work: Title/)).toBeVisible()
  await expect(edge(page, /^Home to Work: Title/)).toBeFocused()
})

test('a save that fails gives the focus back', async ({ page }) => {
  await slowAnswers(page)
  await page.goto(`${page_}?view=list`)
  await editButton(page, 'Work to Outlook').press('Enter')
  const dialog = panel(page)
  await dialog.getByLabel('Level', { exact: true }).selectOption('details')
  const save = dialog.getByRole('button', { name: 'Save' })
  await save.press('Enter')
  const retry = dialog.getByRole('alert').getByRole('button', { name: 'Try again' })
  await expect(retry).toBeVisible()
  await expect(save).toBeFocused()

  const failedAgain = page.waitForResponse((response) => response.request().method() === 'PATCH')
  await retry.press('Enter')
  await failedAgain
  await expect(retry).toBeVisible()
  await expect(dialog.or(save).and(page.locator(':focus'))).toHaveCount(1)
})

for (const width of [390, 1280]) {
  test(`closing the panel of a new connection goes to its control at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 })
    await slowAnswers(page)
    await page.goto(page_)
    await page.getByRole('button', { name: 'New connection' }).press('Enter')
    const sheet = page.getByRole('dialog', { name: 'New connection' })
    await sheet.getByLabel('Source calendar').selectOption({ label: 'Family (anna@example.org)' })
    await sheet.getByLabel('Target calendar').selectOption({ label: 'Home (anna@example.org)' })
    await sheet.getByRole('button', { name: 'Create connection' }).press('Enter')
    await expect(sheet).toBeHidden()
    await expect(panel(page).getByRole('region', { name: 'State' })).toBeVisible()

    await page.keyboard.press('Escape')
    await expect(panel(page)).toBeHidden()
    await expect(
      width === 390 ? editButton(page, 'Family to Home') : edge(page, /^Family to Home/),
    ).toBeFocused()
  })
}
