// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

import { ApiError, ErrorCode } from '@ostendorf-cloud/govue'
import { fireEvent, render, screen, waitFor } from '@testing-library/vue'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'

import de from '../i18n/locales/de.json'
import en from '../i18n/locales/en.json'
import { createAppGovue, createAppI18n, type Locale } from '../i18n'
import { apiClient } from '../api'
import TokensView from './TokensView.vue'

vi.mock('../api', () => ({
  apiClient: { get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), del: vi.fn() },
  csrfToken: { value: undefined },
}))

const endpointValue = 'https://mcp.calbridge.example.org/mcp'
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

function liveTokens(count: number) {
  return Array.from({ length: count }, (_, i) => ({
    ...activeToken,
    id: `token-${i}`,
    name: `Agent ${i}`,
  }))
}

/** setEndpoint puts the meta tag newSPAHandler fills into the page. */
function setEndpoint(value: string | undefined): void {
  document.head.querySelector('meta[name="calbridge-mcp-public-url"]')?.remove()
  if (value === undefined) {
    return
  }
  const meta = document.createElement('meta')
  meta.name = 'calbridge-mcp-public-url'
  meta.content = value
  document.head.append(meta)
}

function mockLoad(tokens: unknown[]) {
  vi.mocked(apiClient.get).mockImplementation((path: string) =>
    Promise.resolve(path === '/me' ? { csrf_token: 'csrf' } : { tokens }),
  )
}

function renderTokensView(locale: Locale = 'en') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'tokens', component: TokensView },
      { path: '/login', name: 'login', component: { template: '<div />' } },
    ],
  })
  const i18n = createAppI18n(locale)
  const govue = createAppGovue(i18n)

  return {
    router,
    user: userEvent.setup(),
    ...render(TokensView, { global: { plugins: [router, i18n, govue] } }),
  }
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
    setEndpoint(endpointValue)
  })

  afterEach(() => {
    setEndpoint(undefined)
  })

  it('shows the endpoint, the tools and the scopes, and says when there is no token', async () => {
    mockLoad([])
    renderTokensView()

    expect(await screen.findByRole('heading', { name: 'MCP access' })).toBeVisible()
    expect(screen.getByDisplayValue(endpointValue)).toBeVisible()
    expect(screen.getByText('No token yet.')).toBeVisible()
    for (const tool of ['list_topology', 'list_grants', 'create_edge', 'update_grant']) {
      expect(screen.getByText(tool)).toBeVisible()
    }
    expect(screen.getAllByText(/^list_|^create_|^update_/, { selector: 'code' })).toHaveLength(9)
    expect(screen.getByText(en.tokens.scopes.write.description, { exact: false })).toBeVisible()
  })

  it('lists tokens with their status, and offers revoke only on a live one', async () => {
    mockLoad([activeToken, revokedToken])
    renderTokensView()

    expect(await screen.findByText('Laptop agent')).toBeVisible()
    expect(screen.getByText('Old script')).toBeVisible()
    expect(screen.getByText('Active')).toBeVisible()
    expect(screen.getByText('Revoked', { selector: 'span' })).toBeVisible()
    expect(screen.getAllByRole('button', { name: 'Revoke' })).toHaveLength(1)
  })

  it('replaces the form with the limit at ten live tokens', async () => {
    mockLoad(liveTokens(10))
    renderTokensView()

    expect(
      await screen.findByText(
        'You have reached the limit of 10 tokens. Revoke one to create another.',
      ),
    ).toBeVisible()
    expect(screen.queryByRole('button', { name: 'Create token' })).toBeNull()
  })

  it('keeps the form at nine live tokens', async () => {
    mockLoad(liveTokens(9))
    renderTokensView()

    expect(await screen.findByRole('button', { name: 'Create token' })).toBeVisible()
  })

  it('does not count a revoked or an expired token against the limit', async () => {
    mockLoad([
      ...liveTokens(9),
      revokedToken,
      { ...activeToken, id: 'token-expired', name: 'Lapsed', expires_at: '2026-01-01T00:00:00Z' },
    ])
    renderTokensView()

    expect(await screen.findByRole('button', { name: 'Create token' })).toBeVisible()
  })

  it('mints a token with the name, scope and lifetime the form holds', async () => {
    mockLoad([])
    vi.mocked(apiClient.post).mockResolvedValue({
      ...activeToken,
      scope: 'write',
      secret: secretValue,
    })
    const { user } = renderTokensView()
    await screen.findByRole('button', { name: 'Create token' })

    await user.type(screen.getByLabelText('Name', { exact: false }), '  Laptop agent ')
    await chooseOption('Scope', 'Read and write')
    await chooseOption('Lifetime', '90 days')
    await user.click(screen.getByRole('button', { name: 'Create token' }))

    await waitFor(() =>
      expect(apiClient.post).toHaveBeenCalledWith('/tokens', {
        name: 'Laptop agent',
        scope: 'write',
        expires_in_days: 90,
      }),
    )
  })

  it('starts the form on 30 days', async () => {
    mockLoad([])
    vi.mocked(apiClient.post).mockResolvedValue({ ...activeToken, secret: secretValue })
    const { user } = renderTokensView()
    await screen.findByRole('button', { name: 'Create token' })

    await user.type(screen.getByLabelText('Name', { exact: false }), 'Laptop agent')
    await user.click(screen.getByRole('button', { name: 'Create token' }))

    await waitFor(() =>
      expect(apiClient.post).toHaveBeenCalledWith('/tokens', {
        name: 'Laptop agent',
        scope: 'read',
        expires_in_days: 30,
      }),
    )
  })

  it('shows the secret once and drops it when it is hidden', async () => {
    mockLoad([])
    vi.mocked(apiClient.post).mockResolvedValue({ ...activeToken, secret: secretValue })
    const { user } = renderTokensView()
    await screen.findByRole('button', { name: 'Create token' })

    await user.type(screen.getByLabelText('Name', { exact: false }), 'Laptop agent')
    await user.click(screen.getByRole('button', { name: 'Create token' }))

    expect(await screen.findByDisplayValue(secretValue)).toBeVisible()
    expect(
      screen.getByText('Copy it now. It is shown once and cannot be read again.'),
    ).toBeVisible()
    // The new row is listed, and never carries the secret.
    expect(screen.getByText('Laptop agent')).toBeVisible()
    expect(document.body.innerHTML.split(secretValue)).toHaveLength(1)

    await user.click(screen.getByRole('button', { name: 'I have copied it' }))

    expect(screen.queryByDisplayValue(secretValue)).toBeNull()
    expect(document.body.innerHTML).not.toContain(secretValue)
  })

  it.each([
    ['a refusal at the cap', 409, 'conflict', 'The request failed. Try again.'],
    ['a server fault', 500, 'internal', 'The request failed. Try again.'],
    ['a rate limit', 429, 'too_many_requests', 'Too many requests. Wait a moment and try again.'],
  ])('maps %s on a mint to the matching problem', async (_name, status, code, text) => {
    mockLoad([])
    vi.mocked(apiClient.post).mockRejectedValue(
      new ApiError({ code, message: 'server text', status }),
    )
    const { user } = renderTokensView()
    await screen.findByRole('button', { name: 'Create token' })

    await user.type(screen.getByLabelText('Name', { exact: false }), 'Laptop agent')
    await user.click(screen.getByRole('button', { name: 'Create token' }))

    expect(await screen.findByRole('alert')).toHaveTextContent(text)
    expect(screen.queryByText('server text')).toBeNull()
  })

  it('revokes a token once the dialog is confirmed', async () => {
    mockLoad([activeToken])
    vi.mocked(apiClient.del).mockResolvedValue(undefined)
    const { user } = renderTokensView()
    await screen.findByText('Laptop agent')

    await user.click(screen.getByRole('button', { name: 'Revoke' }))
    await user.click(await screen.findByRole('button', { name: 'Revoke token' }))

    expect(apiClient.del).toHaveBeenCalledWith('/tokens/token-1')
    await waitFor(() => expect(screen.getByText('Revoked', { selector: 'span' })).toBeVisible())
    expect(screen.queryByRole('button', { name: 'Revoke' })).toBeNull()
  })

  it('redirects to login when the session is not authenticated', async () => {
    vi.mocked(apiClient.get).mockRejectedValue(
      new ApiError({ code: ErrorCode.unauthenticated, message: 'log in first', status: 401 }),
    )
    const { router } = renderTokensView()

    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('login'))
  })

  it('redirects to login when the session expires before a mint', async () => {
    mockLoad([])
    vi.mocked(apiClient.post).mockRejectedValue(
      new ApiError({ code: ErrorCode.unauthenticated, message: 'log in first', status: 401 }),
    )
    const { router, user } = renderTokensView()
    await screen.findByRole('button', { name: 'Create token' })

    await user.type(screen.getByLabelText('Name', { exact: false }), 'Laptop agent')
    await user.click(screen.getByRole('button', { name: 'Create token' }))

    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('login'))
  })

  it('reads in German', async () => {
    mockLoad([activeToken])
    renderTokensView('de')

    expect(await screen.findByRole('heading', { name: 'MCP-Zugang' })).toBeVisible()
    expect(screen.getByRole('heading', { level: 1, name: de.tokens.title })).toBeVisible()
    expect(screen.getByText(de.tokens.scopes.read.description, { exact: false })).toBeVisible()
    expect(screen.getByText(de.tokens.tools.list_topology, { exact: false })).toBeVisible()
    expect(screen.getByRole('button', { name: 'Token erstellen' })).toBeVisible()
  })

  it('hides the MCP section and says why when no endpoint is configured', async () => {
    setEndpoint('')
    mockLoad([activeToken])
    renderTokensView()

    expect(await screen.findByText(en.tokens.noEndpoint)).toBeVisible()
    expect(screen.queryByRole('heading', { name: 'MCP access' })).toBeNull()
    expect(screen.queryByText('Laptop agent')).toBeNull()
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
