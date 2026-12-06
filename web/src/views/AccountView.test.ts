// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

import { ApiError, ErrorCode } from '@ostendorf-cloud/govue'
import { render, screen, waitFor } from '@testing-library/vue'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createMemoryHistory, createRouter } from 'vue-router'

import de from '../i18n/locales/de.json'
import en from '../i18n/locales/en.json'
import { createAppGovue, createAppI18n, type Locale } from '../i18n'
import { apiClient } from '../api'
import AccountView from './AccountView.vue'

vi.mock('../api', () => ({
  apiClient: { get: vi.fn(), post: vi.fn(), put: vi.fn(), patch: vi.fn(), del: vi.fn() },
  csrfToken: { value: undefined },
}))

const info = {
  login: 'owner@example.com',
  password: false,
  has_password: true,
  email: false,
  delete: false,
  oidc: {
    enabled: true,
    linked: true,
    unlink: true,
    providers: [
      { name: 'google', label: 'Google' },
      { name: 'corp', label: 'Corporate SSO' },
    ],
    identities: [{ id: 'identity-1', provider: 'google', label: 'Google' }],
  },
}

function mockLoad(account: unknown = info) {
  vi.mocked(apiClient.get).mockImplementation((path: string) =>
    Promise.resolve(path === '/me' ? { csrf_token: 'csrf' } : account),
  )
}

function renderAccountView(locale: Locale = 'en') {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/', name: 'account', component: AccountView },
      { path: '/login', name: 'login', component: { template: '<div />' } },
    ],
  })
  const i18n = createAppI18n(locale)
  const govue = createAppGovue(i18n)

  return {
    router,
    user: userEvent.setup(),
    ...render(AccountView, { global: { plugins: [router, i18n, govue] } }),
  }
}

function setSearch(search: string): void {
  window.history.replaceState(null, '', `/${search}`)
}

describe('AccountView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setSearch('')
  })

  afterEach(() => {
    setSearch('')
  })

  it('proves the session, then loads the account info from the account route', async () => {
    mockLoad()
    renderAccountView()

    expect(await screen.findByRole('heading', { name: 'Sign-in provider' })).toBeVisible()
    expect(apiClient.get).toHaveBeenCalledWith('/me')
    expect(apiClient.get).toHaveBeenCalledWith('/account/info')
  })

  it('lists the linked identity, one link button per provider and no other section', async () => {
    mockLoad()
    renderAccountView()

    expect(await screen.findByRole('button', { name: 'Corporate SSO' })).toBeVisible()
    expect(screen.getByRole('list', { name: /linked/i })).toHaveTextContent('Google')
    expect(screen.queryByLabelText(/new password/i)).toBeNull()
    expect(screen.queryByRole('button', { name: /delete/i })).toBeNull()
  })

  it('starts a link for the provider pressed and navigates to the answer', async () => {
    mockLoad()
    vi.mocked(apiClient.post).mockResolvedValue({ redirect: 'https://idp.example.org/auth?x=1' })
    const assign = vi.fn()
    vi.stubGlobal('location', { ...window.location, assign })
    const { user } = renderAccountView()

    await user.click(await screen.findByRole('button', { name: 'Corporate SSO' }))

    await waitFor(() =>
      expect(apiClient.post).toHaveBeenCalledWith('/account/oidc/link', { provider: 'corp' }),
    )
    await waitFor(() => expect(assign).toHaveBeenCalledWith('https://idp.example.org/auth?x=1'))
    vi.unstubAllGlobals()
  })

  it('asks for the password and sends it with the identity handle to unlink', async () => {
    mockLoad()
    vi.mocked(apiClient.post).mockResolvedValue(undefined)
    const { user } = renderAccountView()

    await user.type(await screen.findByLabelText(/current password/i), 'correct-horse')
    await user.click(screen.getByRole('button', { name: /^Unlink/ }))
    await user.click(await screen.findByRole('button', { name: /^Unlink$/ }))

    await waitFor(() =>
      expect(apiClient.post).toHaveBeenCalledWith('/account/oidc/unlink', {
        id: 'identity-1',
        current_password: 'correct-horse',
      }),
    )
  })

  it('offers no unlink to an account without a password', async () => {
    mockLoad({ ...info, has_password: false })
    renderAccountView()

    await screen.findByRole('button', { name: 'Corporate SSO' })
    expect(screen.queryByRole('button', { name: /^Unlink/ })).toBeNull()
  })

  it('shows a note when the provider sends the browser back with link=done', async () => {
    setSearch('?link=done')
    mockLoad()
    renderAccountView()

    expect(await screen.findByRole('status')).toBeVisible()
    expect(screen.queryByRole('alert')).toBeNull()
  })

  it('shows an alert when the provider sends the browser back with link=failed', async () => {
    setSearch('?link=failed')
    mockLoad()
    renderAccountView()

    expect(await screen.findByRole('alert')).toBeVisible()
  })

  it('shows no note for any other link value', async () => {
    setSearch('?link=<b>x</b>')
    mockLoad()
    renderAccountView()

    await screen.findByRole('button', { name: 'Corporate SSO' })
    expect(screen.queryByRole('alert')).toBeNull()
    expect(screen.queryByText('x')).toBeNull()
  })

  it('redirects to login when the session is not authenticated', async () => {
    vi.mocked(apiClient.get).mockRejectedValue(
      new ApiError({ code: ErrorCode.unauthenticated, message: 'log in first', status: 401 }),
    )
    const { router } = renderAccountView()

    await vi.waitFor(() => expect(router.currentRoute.value.name).toBe('login'))
    expect(apiClient.get).toHaveBeenCalledTimes(1)
  })

  it('shows a localized error when the session check fails otherwise', async () => {
    vi.mocked(apiClient.get).mockRejectedValue(
      new ApiError({ code: ErrorCode.internal, message: 'server text', status: 500 }),
    )
    renderAccountView()

    expect(await screen.findByRole('alert')).toHaveTextContent(en.account.loadError)
    expect(screen.queryByText('server text')).toBeNull()
  })

  it('links to the other signed-in views with the account marked current', async () => {
    mockLoad()
    renderAccountView()

    const nav = await screen.findByRole('navigation', { name: 'Navigation' })
    expect(nav).toHaveTextContent('Account')
    expect(screen.getByRole('link', { name: 'Account' })).toHaveAttribute('aria-current', 'page')
    expect(screen.getByRole('link', { name: 'API tokens' })).toHaveAttribute('href', '/tokens')
  })

  it('reads in German', async () => {
    mockLoad()
    renderAccountView('de')

    expect(await screen.findByRole('heading', { level: 1, name: de.account.title })).toBeVisible()
    expect(screen.getByText(de.account.lead)).toBeVisible()
  })

  it('has the same keys in German and English', () => {
    const keys = (value: unknown, prefix = ''): string[] =>
      Object.entries(value as Record<string, unknown>).flatMap(([key, child]) =>
        typeof child === 'object' && child !== null
          ? keys(child, `${prefix}${key}.`)
          : [`${prefix}${key}`],
      )

    expect(keys(de.account)).toEqual(keys(en.account))
  })
})
