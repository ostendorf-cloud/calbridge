// Copyright 2026 Simon Ostendorf
// SPDX-License-Identifier: Elastic-2.0

import { render, screen } from '@testing-library/vue'
import { afterEach, describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'

import en from './i18n/locales/en.json'
import App from './App.vue'

function setPublicSiteUrlMeta(content: string | undefined): void {
  document.head.querySelector('meta[name="calbridge-public-site-url"]')?.remove()
  if (content === undefined) {
    return
  }
  const meta = document.createElement('meta')
  meta.setAttribute('name', 'calbridge-public-site-url')
  meta.setAttribute('content', content)
  document.head.appendChild(meta)
}

async function renderApp() {
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [{ path: '/', name: 'home', component: { template: '<p>home</p>' } }],
  })
  const i18n = createI18n({ legacy: false, locale: 'en', messages: { en } })
  await router.push('/')
  await router.isReady()

  return render(App, { global: { plugins: [router, i18n] } })
}

describe('App', () => {
  afterEach(() => {
    setPublicSiteUrlMeta(undefined)
  })

  it('renders the skip link ahead of the current route view', async () => {
    await renderApp()

    expect(screen.getByRole('link', { name: 'Skip to content' })).toHaveAttribute('href', '#main')
    expect(await screen.findByText('home')).toBeVisible()
  })

  it('links imprint, privacy and terms on the public site', async () => {
    setPublicSiteUrlMeta('https://calbridge.example.org')
    await renderApp()

    const hrefs = screen.getAllByRole('link').map((link) => link.getAttribute('href'))
    expect(hrefs).toContain('https://calbridge.example.org/en/imprint')
    expect(hrefs).toContain('https://calbridge.example.org/en/privacy')
    expect(hrefs).toContain('https://calbridge.example.org/en/terms')
    expect(hrefs).not.toContain('https://calbridge.example.org/en/agreement')
  })

  it('renders the footer without legal links when no public site is set', async () => {
    setPublicSiteUrlMeta('')
    await renderApp()

    expect(screen.getByRole('contentinfo')).toBeVisible()
    const hrefs = screen.getAllByRole('link').map((link) => link.getAttribute('href'))
    expect(hrefs).toEqual(['#main'])
  })
})
