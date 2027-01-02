// SPDX-License-Identifier: Elastic-2.0
import { existsSync } from 'node:fs'
import { expect, test, type Page, type TestInfo } from '@playwright/test'
import {
  checkLayout,
  checkLayoutCoverage,
  checkAccountPlacement,
} from '@ostendorf-cloud/ui/scripts/layout.mjs'
import { settingsGroups } from '../app/utils/settings-groups'
import { connectionIds, makeGrants, makeOpenOffers } from '../mock-api/fixtures'

const locales = ['en-US', 'de-DE']
const fragment = '#' + 'A'.repeat(43)
function scenarios(locale: string) {
  const prefix = '/' + locale + '/'
  return [
    {
      name: 'calendars',
      url: prefix + 'calendars',
      ready: 'text=community-calendar-administration-for-the-northern-district@example.org',
    },
    {
      name: 'calendars-account',
      url: prefix + 'calendars?account=' + makeGrants()[0]!.id,
      ready: '[role=dialog] [role=switch]',
    },
    { name: 'connections', url: prefix + 'connections', ready: 'ul [data-connection]' },
    {
      name: 'connections-graph',
      url: prefix + 'connections?view=graph',
      ready: 'main [role=group] button[data-connection]',
    },
    {
      name: 'connections-panel',
      url: prefix + 'connections?connection=' + connectionIds.homeToWork,
      ready: '[role=dialog] form',
    },
    { name: 'shares', url: prefix + 'shares', ready: '[data-tile]' },
    {
      name: 'shares-person',
      url: prefix + 'shares?share=' + makeOpenOffers()[0]!.id,
      ready: '[role=dialog] [data-share]',
    },
    { name: 'account', url: prefix + 'account', ready: '[data-ui-account-part="signed-in devices"] time' },
    { name: 'settings', url: prefix + 'settings', ready: '#activity-log li' },
    { name: 'activity', url: prefix + 'settings?tab=activity', ready: '#activity-log li' },
    { name: 'share', url: prefix + 'shares/accept' + fragment, ready: 'main section button' },
    { name: 'deletion', url: prefix + 'account-deletion' + fragment, ready: 'text=demo@example.org' },
    { name: 'error', url: prefix + 'missing', ready: 'main a[href$="/calendars"]' },
    { name: 'sign-in', url: prefix + 'sign-in', out: true, ready: 'input[type=password]' },
    { name: 'invite', url: prefix + 'invite' + fragment, out: true, ready: 'text=Demo' },
    {
      name: 'mail',
      url: '/account-mail?action=mailLogin&locale=' + locale + fragment,
      out: true,
      ready:
        'button:has-text("' +
        (locale === 'en-US' ? 'Sign in with this link' : 'Mit diesem Link anmelden') +
        '")',
    },
    ...['account', 'sign-in'].map((alias) => ({
      name: alias + '-return',
      url: '/' + alias + '/return',
      out: true,
      ready: 'text=/Canceled|Abgebrochen/i',
    })),
  ]
}
type Scenario = ReturnType<typeof scenarios>[number]
const redirects: Record<string, string> = {
  'index.vue': 'The locale root forwards to calendars or a pending share.',
  'unprefixed/root.vue': 'Chooses a locale for the root.',
  'unprefixed/account.vue': 'Chooses a locale for the account.',
  'unprefixed/account-deletion.vue': 'Forwards the confirmation fragment.',
  'unprefixed/accept.vue': 'Forwards a share offer.',
  'unprefixed/calendars.vue': 'Chooses a locale for calendars.',
  'unprefixed/invite.vue': 'Forwards an invitation.',
  'unprefixed/settings.vue': 'Chooses a locale for settings.',
  'unprefixed/settings-identities.vue': 'Forwards old identity results to settings.',
  'unprefixed/sign-in.vue': 'Chooses a locale for sign-in.',
}
function coverage(locale: string, urls: string[], exceptions = redirects) {
  const routes: Record<string, string> = {
    'unprefixed/mail.vue': '/account-mail',
    'unprefixed/return.vue': '/account/return',
  }
  for (const page of [
    'sign-in',
    'invite',
    'account',
    'account-deletion',
    'settings',
    'shares/accept',
    'connections',
    'calendars',
  ])
    routes[page + '.vue'] = '/' + locale + '/' + page
  routes['shares/index.vue'] = '/' + locale + '/shares'
  checkLayoutCoverage('app/pages', urls, { routes, exceptions })
  for (const { id } of settingsGroups('Activity'))
    if (!urls.includes('/' + locale + '/settings?tab=' + id)) throw new Error('Missing settings group ' + id)
  for (const path of ['/sign-in/return', '/' + locale + '/missing'])
    if (!urls.includes(path)) throw new Error('Missing ' + path)
}
test('every page and settings group has a measurement', () => {
  for (const locale of locales) {
    const urls = scenarios(locale).map((s) => s.url)
    coverage(locale, urls)
    expect(() =>
      coverage(
        locale,
        urls.filter((u) => !u.includes('/calendars')),
      ),
    ).toThrow(/Missing measured page/)
    expect(() => coverage(locale, urls, { ...redirects, 'index.vue': ' ' })).toThrow(
      /Missing layout exception/,
    )
    expect(() =>
      coverage(
        locale,
        urls.filter((u) => !u.includes('?tab=')),
      ),
    ).toThrow(/Missing settings group/)
  }
})

async function prepare(page: Page, locale: string) {
  await page.addInitScript((tag) => {
    localStorage.setItem('ui-locale', tag)
    if (location.pathname.endsWith('/return'))
      sessionStorage.setItem(
        'accounts:provider:/auth',
        JSON.stringify({
          flow: 'login',
          action: 'provider',
          path: location.pathname,
          target: 'google',
          attempt: '0197f2a0-0000-7000-8000-000000000003',
          expires: Date.now() + 240000,
        }),
      )
  }, locale)
  const grants = makeGrants()
  grants[0]!.email = 'community-calendar-administration-for-the-northern-district@example.org'
  grants[0]!.calendars[0]!.name = 'FortbildungskoordinationNordwestUndVeranstaltungsplanung'.repeat(2)
  await page.route('**/v1/grants', (route) => route.fulfill({ json: { items: grants } }))
}
async function ready(page: Page, s: Scenario, theme: string) {
  // A second visit with the same fragment can be a same-document navigation.
  if (s.url.includes('#') && new URL(page.url()).hash) await page.reload()
  await expect(page.locator(s.ready).first()).toBeVisible({ timeout: 3500 })
  await expect(page.locator('html')).toHaveClass(new RegExp(theme))
  expect(new URL(page.url()).hash).toBe('')
  const url = new URL(page.url())
  expect(url.pathname + url.search).toBe(s.url.split('#')[0])
  if (
    [
      'account',
      'activity',
      'settings',
      'share',
      'connections',
      'connections-graph',
      'calendars',
      'shares',
    ].includes(s.name)
  )
    await checkAccountPlacement(page)
}
async function bounds(page: Page, s: Scenario, width: number) {
  if (s.name.startsWith('connections')) await expect(page.locator(s.ready).first()).toBeVisible()
  const frame = page.locator('main [data-layout-frame]').first()
  if (
    ['account', 'settings', 'activity', 'connections', 'connections-graph', 'calendars', 'shares'].includes(
      s.name,
    )
  )
    await expect(frame).toBeVisible()
  if (await frame.count()) {
    const box = await frame.boundingBox()
    const main = await page.locator('main').boundingBox()
    if (!box || !main) throw new Error('Missing frame')
    expect(Math.abs(box.x + box.width / 2 - main.x - main.width / 2)).toBeLessThan(2)
    expect(box.width).toBeLessThanOrEqual(['account', 'settings', 'activity'].includes(s.name) ? 880 : 1280)
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width)
}
async function measure(page: Page, s: Scenario, locale: string, info: TestInfo) {
  let active = 'light'
  try {
    await checkLayout(page, [s.url], async (p, _, theme) => {
      active = theme
      await ready(p, s, theme)
      await bounds(p, s, 390)
    })
  } catch (error) {
    const match = String(error).match(/(390|1280|1920|2560)px (light|dark)/)
    const width = Number(match?.[1] ?? 390)
    const theme = match?.[2] ?? active
    try {
      await page.emulateMedia({ colorScheme: theme === 'dark' ? 'dark' : 'light', reducedMotion: 'reduce' })
      await page.setViewportSize({ width, height: 900 })
      await page.goto(s.url)
      await ready(page, s, theme).catch(() => undefined)
      await page.screenshot({
        path: info.outputPath(['layout', locale, s.name, width, theme].join('-') + '.png'),
      })
    } catch (captureError) {
      info.annotations.push({ type: 'screenshot', description: String(captureError) })
    }
    throw error
  }
}
for (const locale of locales) {
  for (const s of scenarios(locale))
    test('layout ' + s.name + ' in ' + locale, async ({ page }, info) => {
      test.setTimeout(180000)
      await prepare(page, locale)
      await test.step(s.name, async () => {
        expect(
          (await page.request.post('/__mock/reset?mode=' + (s.out ? 'signed-out' : 'offers'))).ok(),
        ).toBeTruthy()
        await measure(page, s, locale, info)
        if (process.env.CALBRIDGE_PICTURES) {
          for (const theme of ['light', 'dark'] as const) {
            await page.emulateMedia({ colorScheme: theme, reducedMotion: 'reduce' })
            await page.setViewportSize({ width: 390, height: 900 })
            await page.goto(s.url)
            await ready(page, s, theme)
            for (const width of [390, 1440, 1920, 2560]) {
              await page.setViewportSize({ width, height: 900 })
              await page.evaluate(async () => {
                await document.fonts.ready
                await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)))
              })
              await bounds(page, s, width)
              await page.screenshot({
                path: '../../../pictures/' + [locale, s.name, width, theme].join('-') + '.png',
              })
            }
          }
        }
      })
    })
}
test('the focused main heading has no frame and controls keep theirs', async ({ page }) => {
  await prepare(page, 'en-US')
  // The pages a provider returns to have no main heading, and an open panel keeps the focus.
  for (const s of scenarios('en-US').filter((s) => !/-(return|account|panel|person)$/.test(s.name))) {
    await page.request.post('/__mock/reset?mode=' + (s.out ? 'signed-out' : 'offers'))
    await page.goto('about:blank')
    await page.goto(s.url)
    const heading = page.locator('main h1').first()
    await expect(page.locator(s.ready).first()).toBeVisible()
    await heading.focus()
    await expect(heading, s.name).toBeFocused()
    await expect(heading, s.name).toHaveCSS('outline-style', 'none')
  }
  await page.request.post('/__mock/reset')
  await page.goto('/en-US/account')
  const edit = page.getByRole('button', { name: 'Edit profile' })
  await expect(edit).toBeEnabled()
  await page.keyboard.press('Tab')
  await expect(edit).toBeFocused()
  await expect(edit).not.toHaveCSS('box-shadow', 'none')
})
test('a failed measurement preserves the reported viewport', async ({ page }, info) => {
  await page.request.post('/__mock/reset')
  await page.addInitScript(() =>
    document.addEventListener('DOMContentLoaded', () => {
      const style = document.createElement('style')
      style.textContent =
        '@media(min-width:1900px) and (prefers-color-scheme:dark){body{min-width:3000px!important}}'
      document.head.append(style)
    }),
  )
  const scenario = scenarios('en-US').find((s) => s.name === 'settings')!
  await expect(measure(page, scenario, 'en-US', info)).rejects.toThrow(/1920px dark/)
  expect(existsSync(info.outputPath('layout-en-US-settings-1920-dark.png'))).toBe(true)
})

test('unprefixed routes and the locale root reach their destinations', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await prepare(page, 'de-DE')
  for (const [source, destination] of Object.entries({
    '/': 'calendars',
    '/de-DE': 'calendars',
    '/account': 'account',
    '/calendars': 'calendars',
    '/settings': 'settings',
    '/settings/identities': 'settings',
    '/shares/accept': 'shares/accept',
    '/account-deletion': 'account-deletion',
  })) {
    await page.goto(source)
    await expect(page).toHaveURL('/de-DE/' + destination)
  }
  await request.post('/__mock/reset?mode=signed-out')
  for (const path of ['/invite', '/sign-in']) {
    await page.goto(path)
    await expect(page).toHaveURL('/de-DE' + path)
  }
})
test('centering follows the folded sidebar and enlarged text', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await prepare(page, 'en-US')
  await page.emulateMedia({ reducedMotion: 'reduce' })
  const names = ['calendars', 'connections', 'connections-graph', 'shares', 'account', 'settings']
  for (const s of scenarios('en-US').filter((s) => names.includes(s.name))) {
    await page.context().clearCookies()
    await page.setViewportSize({ width: 1920, height: 900 })
    await page.goto(s.url)
    await expect(page.locator(s.ready).first()).toBeVisible()
    await bounds(page, s, 1920)
    await page.locator('[data-slot=sidebar-rail]').click()
    await expect.poll(() => page.locator('main').evaluate((el) => el.clientWidth)).toBe(1920)
    await bounds(page, s, 1920)
    await page.setViewportSize({ width: 390, height: 900 })
    await page.addStyleTag({ content: 'html {font-size:200%}' })
    await bounds(page, s, 390)
  }
})
test('readiness failures also retain their picture', async ({ page, request }, info) => {
  await request.post('/__mock/reset')
  const s = { name: 'wrong-page', url: '/en-US/settings', ready: '#activity-log li' }
  await page.route('**/en-US/settings', (route) =>
    route.fulfill({
      contentType: 'text/html',
      body: '<html class="light"><body><ul id="activity-log"><li>Demo</li></ul></body></html>',
    }),
  )
  await page.addInitScript(() => history.replaceState(null, '', '/unexpected'))
  await expect(measure(page, s, 'en-US', info)).rejects.toThrow(/unexpected/)
  expect(existsSync(info.outputPath('layout-en-US-wrong-page-390-light.png'))).toBe(true)
})
