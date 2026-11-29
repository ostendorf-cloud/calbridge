// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

import { ApiError, ErrorCode } from '@ostendorf-cloud/govue'
import { fireEvent, render, screen, waitFor } from '@testing-library/vue'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'

import de from '../i18n/locales/de.json'
import en from '../i18n/locales/en.json'
import { apiClient } from '../api'
import TokensView from './TokensView.vue'

vi.mock('../api', () => ({
  apiClient: { get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), del: vi.fn() },
  csrfToken: { value: undefined },
}))

const secretValue = 'cbt_the-one-copy-of-the-secret'

const activeToken = {
  id: 'token-1',
  name: 'Laptop agent',
  scope: 'read',
  expires_at: '2099-01-01T00:00:00Z',
  revoked_at: null,
  created_at: '2026-11-01T00:00:00Z',
}

const revokedToken = {
  id: 'token-2',
  name: 'Old script',
  scope: 'write',
  expires_at: '2099-01-01T00:00:00Z',
  revoked_at: '2026-11-02T00:00:00Z',
  created_at: '2026-10-01T00:00:00Z',
}

function mockLoad(tokens: unknown[]) {
  vi.mocked(apiClient.get).mockImplementation((path: string) =>
    Promise.resolve(path === '/me' ? { csrf_token: 'csrf' } : { tokens }),
  )
}

function renderTokensView() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'tokens', component: TokensView },
      { path: '/login', name: 'login', component: { template: '<div />' } },
    ],
  })
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })

  return { router, ...render(TokensView, { global: { plugins: [router, i18n] } }) }
}

/** chooseOption drives a GovueSelect the way GrantsView.test.ts does. */
async function chooseOption(comboboxName: string, optionName: string): Promise<void> {
  const trigger = screen.getByRole('combobox', {
    name: new RegExp(`^${comboboxName}( \\(required\\))?$`),
  })
  await fireEvent.keyDown(trigger, { key: 'ArrowDown' })
  const option = await screen.findByRole('option', { name: optionName })
  option.focus()
  await fireEvent.keyDown(option, { key: 'Enter' })
  await waitFor(() => expect(screen.queryByRole('option', { name: optionName })).toBeNull())
}

describe('TokensView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('lists tokens with their scope and status, and offers revoke only on a live one', async () => {
    mockLoad([activeToken, revokedToken])
    renderTokensView()

    expect(await screen.findByText('Laptop agent')).toBeVisible()
    expect(screen.getByText(/Read only · Active/)).toBeVisible()
    expect(screen.getByText(/Read and write · Revoked/)).toBeVisible()
    expect(screen.getAllByRole('button', { name: 'Revoke' })).toHaveLength(1)
  })

  it('mints a token with the name, scope and lifetime the form holds', async () => {
    mockLoad([])
    vi.mocked(apiClient.post).mockResolvedValue({
      ...activeToken,
      scope: 'write',
      secret: secretValue,
    })
    const user = userEvent.setup()
    renderTokensView()
    await screen.findByRole('heading', { name: 'Create a token' })

    await user.type(screen.getByLabelText('Name', { exact: false }), '  Laptop agent ')
    await chooseOption('Scope', 'Read and write')
    await chooseOption('Valid for', '90 days')
    await user.click(screen.getByRole('button', { name: 'Create token' }))

    await waitFor(() =>
      expect(apiClient.post).toHaveBeenCalledWith('/tokens', {
        name: 'Laptop agent',
        scope: 'write',
        expires_in_days: 90,
      }),
    )
  })

  it('shows the secret once, next to the sentence that says so, and drops it on dismiss', async () => {
    mockLoad([])
    vi.mocked(apiClient.post).mockResolvedValue({ ...activeToken, secret: secretValue })
    const user = userEvent.setup()
    renderTokensView()
    await screen.findByRole('heading', { name: 'Create a token' })

    await user.type(screen.getByLabelText('Name', { exact: false }), 'Laptop agent')
    await user.click(screen.getByRole('button', { name: 'Create token' }))

    expect(await screen.findByTestId('token-secret')).toHaveTextContent(secretValue)
    expect(screen.getByText(/It is shown once/)).toBeVisible()
    // The row in the list never carries the secret.
    expect(screen.getAllByText(secretValue)).toHaveLength(1)

    await user.click(screen.getByRole('button', { name: 'I have copied it' }))

    expect(screen.queryByText(secretValue)).toBeNull()
    expect(screen.getByText('Laptop agent')).toBeVisible()
  })

  it('does not mint a token without a name', async () => {
    mockLoad([])
    const user = userEvent.setup()
    renderTokensView()
    await screen.findByRole('heading', { name: 'Create a token' })

    await user.click(screen.getByRole('button', { name: 'Create token' }))

    expect(await screen.findByText('Please give the token a name.')).toBeVisible()
    expect(apiClient.post).not.toHaveBeenCalled()
  })

  it('revokes a token once the dialog is confirmed', async () => {
    mockLoad([activeToken])
    vi.mocked(apiClient.del).mockResolvedValue(undefined)
    const user = userEvent.setup()
    renderTokensView()
    await screen.findByText('Laptop agent')

    await user.click(screen.getByRole('button', { name: 'Revoke' }))
    await user.click(screen.getByRole('button', { name: 'Revoke the token' }))

    expect(apiClient.del).toHaveBeenCalledWith('/tokens/token-1')
    await waitFor(() => expect(screen.getByText(/Read only · Revoked/)).toBeVisible())
  })

  it('redirects to login when the session is not authenticated', async () => {
    vi.mocked(apiClient.get).mockRejectedValue(
      new ApiError({ code: ErrorCode.unauthenticated, message: 'log in first', status: 401 }),
    )
    const { router } = renderTokensView()

    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('login'))
  })

  it('has the same keys in German and English', () => {
    const keys = (value: unknown, prefix = ''): string[] =>
      Object.entries(value as Record<string, unknown>).flatMap(([key, child]) =>
        typeof child === 'object' && child !== null
          ? keys(child, `${prefix}${key}.`)
          : [`${prefix}${key}`],
      )

    expect(keys(de.tokens)).toEqual(keys(en.tokens))
  })
})
