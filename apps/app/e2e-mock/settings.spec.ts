// SPDX-License-Identifier: Elastic-2.0
import { expect, test, type Page } from '@playwright/test'
import { expectSettingsAccessible } from '../e2e/fixtures'

test('legacy links retain the tab and fragment', async ({ page }) => {
  await page.goto('/settings/identities?error=identity_in_use')
  await expect(page.getByText('Could not add this sign-in method.')).toBeVisible()
  await page.goto('/settings/identities?linked=microsoft&tab=general#account')
  await expect(page.getByText('Sign-in method added.')).toBeVisible()
  await expect(page).toHaveURL(/account\?panel=linked-sign-ins#account$/)
  await page.reload()
  await expect(page.getByRole('dialog')).toBeVisible()
  await expect(page.getByText('Sign-in method added.')).toHaveCount(0)
})
test('account panels keep failed input and refresh the menu on save', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await page.goto('/en-US/settings?tab=general')
  await expectSettingsAccessible(page)
  const edit = page.getByRole('button', { name: 'Edit profile' })
  await edit.press('Enter')
  const name = page.getByLabel('Display name')
  await name.fill('Draft')
  await page.route(
    '**/accounts/current/profile',
    (route) => route.fulfill({ status: 500, json: { code: 'internal' } }),
    { times: 1 },
  )
  const save = page.getByRole('button', { name: 'Save name' })
  await save.click()
  await expect(save).toBeEnabled()
  await expect(name).toHaveValue('Draft')
  await save.click()
  await page.keyboard.press('Escape')
  await expect(edit).toBeFocused()
  await expect(page.getByRole('button', { name: 'Draft' })).toBeVisible()
  await page.reload()
  await expect(page.getByRole('button', { name: 'Draft' })).toBeVisible()
  await page.getByRole('button', { name: 'Export data' }).click()
  await expect(page.getByRole('dialog').getByRole('link')).toHaveAttribute('href', '/v1/me/export')
})
test('a message stays in the panel of its action', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await page.goto('/en-US/account')
  const edit = page.getByRole('button', { name: 'Edit profile' })
  const panel = page.getByRole('dialog')
  const error = 'Something went wrong. Please try again.'
  let release = () => {}
  const save = async (held = false) => {
    // The page reads the same address once while it loads.
    await expect(edit).toBeVisible()
    await page.route(
      '**/accounts/current/profile',
      async (route) => {
        if (held) await new Promise<void>((resolve) => (release = resolve))
        await route.fulfill({ status: 500, json: { code: 'internal' } })
      },
      { times: 1 },
    )
    await edit.click()
    await panel.getByLabel('Display name').fill('Draft')
    await panel.getByRole('button', { name: 'Save name' }).click()
  }
  const openPasskeys = async () => {
    await page.keyboard.press('Escape')
    await expect(panel).toHaveCount(0)
    await page.getByRole('button', { name: /^Passkeys/ }).click()
    await expect(panel.getByRole('button', { name: 'Add a passkey' })).toBeVisible()
  }
  await save()
  await expect(panel.getByText(error)).toBeVisible()
  await openPasskeys()
  await expect(panel.getByText(error)).toHaveCount(0)
  await page.keyboard.press('Escape')
  await edit.click()
  await expect(panel.getByLabel('Display name')).toBeVisible()
  await expect(panel.getByText(error)).toHaveCount(0)
  await page.keyboard.press('Escape')
  await expect(panel).toHaveCount(0)

  // The panel closes while the action still runs, so its message arrives in the next panel.
  await save(true)
  await expect(panel.getByText('Please wait…')).toBeVisible()
  await openPasskeys()
  const answered = page.waitForResponse('**/accounts/current/profile')
  release()
  await answered
  await expect(panel.getByRole('button', { name: 'Add a passkey' })).toBeEnabled()
  await expect(panel.getByText(error)).toHaveCount(0)
})

for (const { kind, row, action, path, answer, text } of [
  {
    kind: 'API key',
    row: /^API keys/,
    action: 'Create API key',
    path: '**/accounts/current/api-keys',
    answer: { id: 'key', name: 'Demo', scope: 'read', secret: 'demo-secret' },
    text: 'demo-secret',
  },
  {
    kind: 'set of recovery codes',
    row: 'Second factor',
    action: 'Replace recovery codes',
    path: '**/accounts/current/totp/recovery-codes',
    answer: { recovery_codes: ['demo-code-1', 'demo-code-2'] },
    text: /demo-code-1\s+demo-code-2/,
  },
])
  for (const next of ['same', 'profile'] as const)
    test(`a new ${kind} that arrives after going back shows in the ${next} panel`, async ({
      page,
      request,
    }) => {
      await request.post('/__mock/reset')
      await setSecondFactor(page, true)
      let release = () => {}
      await page.route(path, async (route) => {
        if (route.request().method() !== 'POST') return route.fallback()
        await new Promise<void>((resolve) => (release = resolve))
        await route.fulfill({ status: 201, json: answer })
      })
      await page.goto('/en-US/account')
      const origin = page.getByRole(kind === 'API key' ? 'button' : 'switch', { name: row })
      const edit = page.getByRole('button', { name: 'Edit profile' })
      await origin.click()
      await page.getByRole('button', { name: action }).click()
      const form = page.getByRole('dialog', { name: action })
      if (kind === 'API key') {
        await form.getByLabel('Name').fill('Demo')
        await form.getByLabel('Scope').fill('read')
      }
      const sent = page.waitForRequest((r) => r.method() === 'POST' && r.url().includes('/accounts/current/'))
      await form.getByRole('button', { name: action }).click()
      await sent
      await page.goBack()
      await expect(page.getByRole('dialog')).toHaveCount(0)

      // The page reads the account again after the answer. The deletion status comes last.
      const loaded = page.waitForResponse('**/accounts/current/deletion')
      release()
      await loaded
      const shown = page.getByText(text)
      await (next === 'same' ? origin : edit).click()
      await expect(shown).toBeVisible()
      const result = page.getByRole('dialog').filter({ has: shown })
      await result.getByRole('button', { name: 'Close' }).first().click()
      await expect(shown).toHaveCount(0)
      await expect(page.getByRole('dialog')).toHaveCount(1)
      await expect(page.getByRole('dialog').getByText('Saved')).toHaveCount(0)

      await page.keyboard.press('Escape')
      await expect(page.getByRole('dialog')).toHaveCount(0)
      await origin.click()
      await expect(page.getByRole('button', { name: action })).toBeEnabled()
      await expect(shown).toHaveCount(0)
    })

async function setSecondFactor(page: Page, enabled: boolean) {
  await page.route('**/accounts/current/sign-in-methods', async (route) => {
    const response = await route.fetch()
    await route.fulfill({ json: { ...(await response.json()), totp_enabled: enabled } })
  })
}
for (const colorScheme of ['light', 'dark'] as const)
  test('the switch of the second factor shows its state in ' + colorScheme, async ({ page, request }) => {
    await request.post('/__mock/reset')
    await page.emulateMedia({ colorScheme, reducedMotion: 'reduce' })
    const track = page.getByRole('switch', { name: 'Second factor' })
    const colors: string[] = []
    for (const enabled of [false, true]) {
      await setSecondFactor(page, enabled)
      await page.goto('/en-US/account')
      await expect(track).toBeChecked({ checked: enabled })
      await expect(page.getByText(enabled ? 'Code from an app' : 'Off', { exact: true })).toBeVisible()
      const color = await track.evaluate((element) => getComputedStyle(element).backgroundColor)
      expect(color).not.toMatch(/^(transparent|rgba\(0, 0, 0, 0\))$/)
      colors.push(color)
      await track.click()
      await expect(page.getByRole('dialog', { name: 'Second factor' })).toBeVisible()
    }
    expect(colors[0]).not.toBe(colors[1])
  })
test('account rows summarize what the account holds', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await page.goto('/en-US/account')
  for (const name of [
    'Passkeys 1 passkey',
    'Password Set',
    'Linked sign-ins Google',
    'API keys No keys',
    'Export data Everything in one file',
    'Delete account With confirmation by email',
  ])
    await expect(page.getByRole('button', { name, exact: true })).toBeVisible()
  await page.goto('/de-DE/account')
  await expect(page.getByRole('button', { name: 'API-Schlüssel Keine Schlüssel', exact: true })).toBeVisible()
})
test('ending other sessions survives reload', async ({ page, request }) => {
  await request.post('/__mock/reset')
  await page.goto('/en-US/account')
  const devices = page.getByRole('region', { name: 'Signed-in devices' }).getByRole('listitem')
  await expect(devices).toHaveCount(2)
  await page.route(
    '**/sessions/logout-others',
    (route) => route.fulfill({ status: 500, json: { code: 'internal' } }),
    { times: 1 },
  )
  await page.getByRole('button', { name: 'Sign out all other devices' }).click()
  await expect(page.getByText('Could not sign out.')).toBeVisible()
  await expect(devices).toHaveCount(2)
  await page.getByRole('button', { name: 'Sign out all other devices' }).click()
  await expect(devices).toHaveCount(1)
  await page.reload()
  await expect(devices).toHaveText([/This device/])
})

test('signing out all sessions requires confirmation and leaves the protected page', async ({
  page,
  request,
}) => {
  await request.post('/__mock/reset')
  await page.goto('/en-US/account')
  await page.getByRole('button', { name: 'Sign out all devices', exact: true }).click()
  const confirm = page.getByRole('alertdialog')
  await expect(confirm).toBeVisible()
  expect((await request.get('/v1/me')).ok()).toBe(true)
  await confirm.getByRole('button', { name: 'Sign out all devices?' }).click()
  await expect(page).toHaveURL('/en-US/sign-in')
  expect((await request.get('/v1/me')).status()).toBe(401)
})
